// Package avatar stores and serves custom avatars for administrators and users.
// Images are validated (PNG, JPEG, GIF or WebP, up to 1 MB; SVG is refused to
// prevent same-origin script execution) and stored in account_avatars so SQLite
// and PostgreSQL backups preserve them automatically without bloating user rows.
package avatar

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/pkg/safehttp"
)

// MaxBytes is the largest avatar accepted (1 MB).
const MaxBytes = 1 << 20

var allowed = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/gif":  true,
	"image/webp": true,
}

// Serve writes the stored avatar image for (kind, subjectID) with ETag support.
// When kind == "user" has no standalone avatar and belongs to an administrator
// (users.admin_id), it falls back to that administrator's avatar.
func Serve(c *gin.Context, db *gorm.DB, kind, subjectID string) error {
	var av model.AccountAvatar
	err := db.Where("subject_kind = ? AND subject_id = ?", kind, subjectID).Take(&av).Error
	if errors.Is(err, gorm.ErrRecordNotFound) && kind == auth.KindUser {
		var u model.User
		if db.Select("admin_id").Where("id = ?", subjectID).Take(&u).Error == nil && u.AdminID != nil && *u.AdminID != "" {
			err = db.Where("subject_kind = ? AND subject_id = ?", auth.KindAdmin, *u.AdminID).Take(&av).Error
		}
	}
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return httpx.NotFound("avatar")
		}
		return err
	}
	ct := av.ContentType
	if !allowed[ct] {
		ct = http.DetectContentType(av.Data)
		if !allowed[ct] {
			return httpx.NotFound("avatar")
		}
	}
	etag := `"avatar-` + av.SubjectKind + `-` + av.SubjectID + `-` + strconv.FormatInt(av.Version, 10) + `"`
	c.Header("ETag", etag)
	c.Header("Cache-Control", "private, max-age=300")
	c.Header("X-Content-Type-Options", "nosniff")
	if c.GetHeader("If-None-Match") == etag {
		c.Status(http.StatusNotModified)
		return nil
	}
	c.Data(http.StatusOK, ct, av.Data)
	return nil
}

// ServeAdminView serves any user's or administrator's avatar to an authorized admin.
func ServeAdminView(c *gin.Context, db *gorm.DB) error {
	p := auth.FromGin(c)
	if p == nil {
		return httpx.Unauthenticated("authentication required")
	}
	kind := c.Param("kind")
	id := c.Param("id")
	switch kind {
	case auth.KindAdmin:
		if p.ID != id && !p.Has("admins:read") {
			return httpx.Forbidden("missing permission: admins:read")
		}
	case auth.KindUser:
		if !p.Has("users:read") {
			return httpx.Forbidden("missing permission: users:read")
		}
	default:
		return httpx.NotFound("avatar")
	}
	return Serve(c, db, kind, id)
}

// Upload saves an uploaded multipart image file ("file") as the caller's avatar.
func Upload(c *gin.Context, db *gorm.DB, kind, subjectID string) error {
	fh, err := c.FormFile("file")
	if err != nil {
		return httpx.InvalidField("file", "choose an image")
	}
	if fh.Size > MaxBytes {
		return httpx.InvalidField("file", "the image is larger than 1 MB")
	}
	f, err := fh.Open()
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return err
	}
	if len(data) > MaxBytes {
		return httpx.InvalidField("file", "the image is larger than 1 MB")
	}
	ct := http.DetectContentType(data)
	if !allowed[ct] {
		return httpx.InvalidField("file", "PNG, JPEG, GIF or WebP only")
	}
	return save(c, db, kind, subjectID, ct, data, fmt.Sprintf("上传头像（%d KB）", (len(data)+1023)/1024))
}

// FromURL downloads an avatar once from an HTTP(S) image link using safehttp.
func FromURL(c *gin.Context, db *gorm.DB, kind, subjectID string) error {
	var in struct {
		URL string `json:"url"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	raw := strings.TrimSpace(in.URL)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(raw) > 2048 {
		return httpx.InvalidField("url", "an http(s) image link")
	}
	hc := safehttp.New(safehttp.Options{Timeout: 15 * time.Second, MaxBodyBytes: MaxBytes})
	data, _, status, err := hc.Get(c.Request.Context(), raw, map[string]string{"Accept": "image/*"})
	switch {
	case errors.Is(err, safehttp.ErrTooLarge):
		return httpx.InvalidField("url", "the image is larger than 1 MB")
	case err != nil:
		return httpx.InvalidField("url", "download failed: "+err.Error())
	case status != http.StatusOK:
		return httpx.InvalidField("url", fmt.Sprintf("download failed: HTTP %d", status))
	}
	ct := http.DetectContentType(data)
	if !allowed[ct] {
		return httpx.InvalidField("url", "PNG, JPEG, GIF or WebP only")
	}
	return save(c, db, kind, subjectID, ct, data, fmt.Sprintf("从链接设置头像（%s，%d KB）", u.Host, (len(data)+1023)/1024))
}

// Reset removes the custom avatar and restores the default initial avatar.
func Reset(c *gin.Context, db *gorm.DB, kind, subjectID string) error {
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("subject_kind = ? AND subject_id = ?", kind, subjectID).Delete(&model.AccountAvatar{}).Error; err != nil {
			return err
		}
		return updateVersion(tx, kind, subjectID, 0)
	})
	resType := "users"
	if kind == auth.KindAdmin {
		resType = "admins"
	}
	audit.Record(c.Request.Context(), db, audit.Entry{
		Action: "profile.avatar", ResourceType: resType, ResourceID: subjectID, Summary: "恢复默认头像", Err: err,
	})
	if err != nil {
		return err
	}
	httpx.OK(c, gin.H{"avatar_version": int64(0)})
	return nil
}

func save(c *gin.Context, db *gorm.DB, kind, subjectID, ct string, data []byte, summary string) error {
	now := time.Now().UTC()
	ver := now.UnixMilli()
	if ver <= 0 {
		ver = 1
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		row := model.AccountAvatar{
			SubjectKind: kind,
			SubjectID:   subjectID,
			ContentType: ct,
			Data:        data,
			Version:     ver,
			UpdatedAt:   now,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "subject_kind"}, {Name: "subject_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"content_type", "data", "version", "updated_at"}),
		}).Create(&row).Error; err != nil {
			return err
		}
		return updateVersion(tx, kind, subjectID, ver)
	})
	resType := "users"
	if kind == auth.KindAdmin {
		resType = "admins"
	}
	audit.Record(c.Request.Context(), db, audit.Entry{
		Action: "profile.avatar", ResourceType: resType, ResourceID: subjectID, Summary: summary, Err: err,
	})
	if err != nil {
		return err
	}
	httpx.OK(c, gin.H{"avatar_version": ver})
	return nil
}

func updateVersion(tx *gorm.DB, kind, subjectID string, ver int64) error {
	if kind == auth.KindAdmin {
		if err := tx.Model(&model.Admin{}).Where("id = ?", subjectID).Update("avatar_version", ver).Error; err != nil {
			return err
		}
		// Keep the administrator's linked user row in sync so user cards show it too.
		return tx.Model(&model.User{}).Where("admin_id = ?", subjectID).Update("avatar_version", ver).Error
	}
	return tx.Model(&model.User{}).Where("id = ?", subjectID).Update("avatar_version", ver).Error
}
