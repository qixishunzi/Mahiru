package user

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/pkg/id"
	"mahiru/pkg/secret"
)

// Invite links replace open registration: an administrator creates a
// single-use link that expires, the invited person opens it and chooses their
// own user name, email and password.

// InviteMaxHours bounds an invite's lifetime (30 days).
const InviteMaxHours = 720

// InvitePath is the user-center page of an invite token.
func InvitePath(token string) string { return "/invite/" + token }

// HashInviteToken is the lookup key of an invite token.
func HashInviteToken(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])
}

type inviteView struct {
	model.UserInvite
	Status string `json:"status"` // active used expired
	Path   string `json:"path"`
	URL    string `json:"url"` // "" when the panel public URL is not set
}

func (m *module) inviteView(iv model.UserInvite, now time.Time) inviteView {
	v := inviteView{UserInvite: iv, Status: "active"}
	switch {
	case iv.UsedAt != nil:
		v.Status = "used"
	case !iv.ExpiresAt.After(now):
		v.Status = "expired"
	}
	if v.Status == "active" {
		v.Path = InvitePath(iv.Token.Plain())
		site := m.d.Settings.Site()
		base := site.PublicURL
		// with the user entrance, users are sent to the subscription address
		if site.UserPortalOnSubscription && site.SubscriptionURL != "" {
			base = site.SubscriptionURL
		}
		if base = strings.TrimSuffix(base, "/"); base != "" {
			v.URL = base + v.Path
		}
	}
	return v
}

func (m *module) listInvites(c *gin.Context) error {
	var ivs []model.UserInvite
	if err := m.d.DB.Order("created_at desc").Limit(200).Find(&ivs).Error; err != nil {
		return err
	}
	now := time.Now()
	out := make([]inviteView, 0, len(ivs))
	for _, iv := range ivs {
		out = append(out, m.inviteView(iv, now))
	}
	httpx.OK(c, out)
	return nil
}

func (m *module) createInvite(c *gin.Context) error {
	var in struct {
		ExpiresHours int    `json:"expires_hours"`
		Remark       string `json:"remark"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if in.ExpiresHours == 0 {
		in.ExpiresHours = 7 * 24
	}
	if in.ExpiresHours < 1 || in.ExpiresHours > InviteMaxHours {
		return httpx.InvalidField("expires_hours", "1 to 720 hours")
	}
	if len(in.Remark) > 255 {
		return httpx.InvalidField("remark", "at most 255 characters")
	}
	tok := id.Token(24)
	iv := model.UserInvite{TokenHash: HashInviteToken(tok), Token: secret.String(tok),
		ExpiresAt: time.Now().Add(time.Duration(in.ExpiresHours) * time.Hour).UTC(), CreatedBy: auth.FromGin(c).ID, Remark: strings.TrimSpace(in.Remark)}
	err := m.d.DB.Create(&iv).Error
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "users.invite", ResourceType: "user_invites", ResourceID: iv.ID, Summary: iv.Remark, Err: err})
	if err != nil {
		return err
	}
	httpx.Created(c, m.inviteView(iv, time.Now()))
	return nil
}

func (m *module) deleteInvite(c *gin.Context) error {
	res := m.d.DB.Where("id = ?", c.Param("id")).Delete(&model.UserInvite{})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "users.invite_revoke", ResourceType: "user_invites", ResourceID: c.Param("id"), Err: res.Error})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return httpx.NotFound("invite")
	}
	httpx.NoContent(c)
	return nil
}

// ErrInviteInvalid is returned for unknown, used and expired invites alike, so
// the response does not tell which tokens once existed.
var ErrInviteInvalid = httpx.NotFound("invite")

// FindInvite returns the usable invite of token.
func FindInvite(db *gorm.DB, token string, now time.Time) (*model.UserInvite, error) {
	if strings.TrimSpace(token) == "" {
		return nil, ErrInviteInvalid
	}
	var iv model.UserInvite
	if err := db.Where("token_hash = ?", HashInviteToken(token)).Take(&iv).Error; err != nil {
		return nil, ErrInviteInvalid
	}
	if iv.UsedAt != nil || !iv.ExpiresAt.After(now) {
		return nil, ErrInviteInvalid
	}
	return &iv, nil
}

// AcceptInvite creates the user of an invite and uses the invite up, in one
// transaction: a link can only ever create one account.
func AcceptInvite(db *gorm.DB, token, username, email, password string) (*model.User, error) {
	if password == "" {
		return nil, httpx.InvalidField("password", "is required")
	}
	var created *model.User
	err := db.Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		iv, err := FindInvite(tx, token, now)
		if err != nil {
			return err
		}
		created, err = CreateUser(tx, createInput{Username: username, Email: email, Password: password,
			Remark: iv.Remark}, "")
		if err != nil {
			return err
		}
		res := tx.Model(&model.UserInvite{}).Where("id = ? AND used_at IS NULL", iv.ID).
			Updates(map[string]any{"used_at": now, "user_id": created.ID})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrInviteInvalid // used concurrently
		}
		return nil
	})
	if err != nil {
		var he *httpx.Error
		if errors.As(err, &he) {
			return nil, he
		}
		return nil, err
	}
	return created, nil
}
