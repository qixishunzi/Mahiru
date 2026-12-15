package model

import (
	"time"

	"mahiru/pkg/secret"
)

// Status values shared by several entities.
const (
	StatusActive   = "active"
	StatusDisabled = "disabled"
	StatusBanned   = "banned"
)

// Role is an RBAC role.
type Role struct {
	Base
	Name        string         `gorm:"size:64;uniqueIndex" json:"name"`
	Description string         `gorm:"size:255" json:"description"`
	Builtin     bool           `json:"builtin"`
	Permissions JSON[[]string] `json:"permissions"`
}

func (Role) IDPrefix() string { return "rol" }

// Admin is a back-office operator.
type Admin struct {
	Base
	Username      string         `gorm:"size:64;uniqueIndex" json:"username"`
	Email         string         `gorm:"size:255" json:"email"`
	PasswordHash  string         `gorm:"size:255" json:"-"`
	RoleID        string         `gorm:"size:40;index" json:"role_id"`
	Status        string         `gorm:"size:16;default:active" json:"status"`
	TOTPSecret    secret.String  `json:"-"`
	TOTPEnabled   bool           `json:"totp_enabled"`
	RecoveryCodes JSON[[]string] `json:"-"`
	TelegramID    *int64         `gorm:"uniqueIndex" json:"telegram_id,omitempty"`
	LastLoginAt   *time.Time     `json:"last_login_at"`
	LastLoginIP   string         `gorm:"size:64" json:"last_login_ip"`
	AvatarVersion int64          `json:"avatar_version"`
	Remark        string         `gorm:"size:512" json:"remark"`
}

func (Admin) TableName() string { return "administrators" }
func (Admin) IDPrefix() string  { return "adm" }

// UserGroup groups users.
type UserGroup struct {
	Base
	Name        string `gorm:"size:64;uniqueIndex" json:"name"`
	Description string `gorm:"size:255" json:"description"`
	Sort        int    `json:"sort"`
}

func (UserGroup) IDPrefix() string { return "ugr" }

// User is an end user of the proxy service.
type User struct {
	Base
	Username     string  `gorm:"size:64;uniqueIndex" json:"username"`
	Email        *string `gorm:"size:255;uniqueIndex" json:"email"`
	PasswordHash string  `gorm:"size:255" json:"-"`
	GroupID      *string `gorm:"size:40;index" json:"group_id"`
	ParentID     *string `gorm:"size:40;index" json:"parent_id"` // sub-account of
	Status       string  `gorm:"size:16;default:active;index" json:"status"`
	SpeedUpBps   int64   `json:"speed_up_bps"`   // 0 = inherit from plan
	SpeedDownBps int64   `json:"speed_down_bps"` // 0 = inherit
	ConnLimit    int     `json:"conn_limit"`
	DeviceLimit  int     `json:"device_limit"`
	// NodeLimits override every other limit on single nodes (node id -> override).
	NodeLimits    JSON[map[string]NodeLimitOverride] `json:"node_limits"`
	RatioNum      uint64                             `gorm:"default:1" json:"ratio_num"`
	RatioDen      uint64                             `gorm:"default:1" json:"ratio_den"`
	TelegramID    *int64                             `gorm:"uniqueIndex" json:"telegram_id"`
	Remark        string                             `gorm:"size:1024" json:"remark"`
	LastLoginAt   *time.Time                         `json:"last_login_at"`
	LastActiveAt  *time.Time                         `json:"last_active_at"`
	BannedReason  string                             `gorm:"size:255" json:"banned_reason"`
	AvatarVersion int64                              `json:"avatar_version"`
	// AdminID: the administrator this account belongs to (an administrator is
	// also a user; internal/user/adminuser.go)
	AdminID *string `gorm:"size:40;uniqueIndex" json:"admin_id"`
}

func (User) IDPrefix() string { return "usr" }

// UserSelf is the account as the user center returns it.
type UserSelf struct {
	ID            string     `json:"id"`
	CreatedAt     time.Time  `json:"created_at"`
	Username      string     `json:"username"`
	Email         *string    `json:"email"`
	Status        string     `json:"status"`
	TelegramID    *int64     `json:"telegram_id"`
	LastLoginAt   *time.Time `json:"last_login_at"`
	LastActiveAt  *time.Time `json:"last_active_at"`
	BannedReason  string     `json:"banned_reason"`
	AvatarVersion int64      `json:"avatar_version"`
}

// Self returns the user center's view of the account.
func (u *User) Self() UserSelf {
	return UserSelf{ID: u.ID, CreatedAt: u.CreatedAt, Username: u.Username, Email: u.Email, Status: u.Status,
		TelegramID: u.TelegramID, LastLoginAt: u.LastLoginAt, LastActiveAt: u.LastActiveAt, BannedReason: u.BannedReason,
		AvatarVersion: u.AvatarVersion}
}

// AccountAvatar stores the custom avatar image of an administrator or user.
// Kept in its own table so listing users or administrators never loads image
// bytes, while database backups (SQLite and PostgreSQL) preserve avatars.
type AccountAvatar struct {
	SubjectKind string    `gorm:"primaryKey;size:8" json:"subject_kind"` // admin | user
	SubjectID   string    `gorm:"primaryKey;size:40" json:"subject_id"`
	ContentType string    `gorm:"size:32" json:"content_type"`
	Data        []byte    `json:"-"`
	Version     int64     `json:"version"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Session is a browser login session (admin or user).
type Session struct {
	Base
	SubjectKind string    `gorm:"size:8;index:idx_sess_subject" json:"subject_kind"` // admin | user
	SubjectID   string    `gorm:"size:40;index:idx_sess_subject" json:"subject_id"`
	TokenHash   string    `gorm:"size:64;uniqueIndex" json:"-"`
	CSRFToken   string    `gorm:"size:64" json:"-"`
	IP          string    `gorm:"size:64" json:"ip"`
	UserAgent   string    `gorm:"size:255" json:"user_agent"`
	ExpiresAt   time.Time `gorm:"index" json:"expires_at"`
	LastSeenAt  time.Time `json:"last_seen_at"`
	MFAVerified bool      `json:"mfa_verified"`
}

func (Session) TableName() string { return "user_sessions" }
func (Session) IDPrefix() string  { return "ses" }

// APIToken grants programmatic access with scopes.
type APIToken struct {
	Base
	Name         string         `gorm:"size:64" json:"name"`
	AdminID      string         `gorm:"size:40;index" json:"admin_id"`
	TokenHash    string         `gorm:"size:64;uniqueIndex" json:"-"`
	Prefix       string         `gorm:"size:16" json:"prefix"`
	Scopes       JSON[[]string] `json:"scopes"`
	ExpiresAt    *time.Time     `json:"expires_at"`
	RevokedAt    *time.Time     `json:"revoked_at"`
	AllowedCIDRs JSON[[]string] `json:"allowed_cidrs"`
	RatePerMin   int            `json:"rate_per_min"`
	LastUsedAt   *time.Time     `json:"last_used_at"`
	LastUsedIP   string         `gorm:"size:64" json:"last_used_ip"`
	UseCount     int64          `json:"use_count"`
	MCP          bool           `json:"mcp"`
}

func (APIToken) IDPrefix() string { return "tok" }

// AuditLog records administrative actions.
type AuditLog struct {
	Base
	ActorKind    string               `gorm:"size:16;index" json:"actor_kind"` // admin user api_token system agent telegram
	ActorID      string               `gorm:"size:40;index" json:"actor_id"`
	ActorName    string               `gorm:"size:64" json:"actor_name"`
	Action       string               `gorm:"size:64;index" json:"action"`
	ResourceType string               `gorm:"size:48;index" json:"resource_type"`
	ResourceID   string               `gorm:"size:40;index" json:"resource_id"`
	Summary      string               `gorm:"size:512" json:"summary"`
	Diff         JSON[map[string]any] `json:"diff"`
	Result       string               `gorm:"size:16" json:"result"` // ok | failed
	Error        string               `gorm:"size:512" json:"error"`
	IP           string               `gorm:"size:64" json:"ip"`
	RequestID    string               `gorm:"size:40" json:"request_id"`
}

func (AuditLog) IDPrefix() string { return "aud" }

// LoginLog records authentication attempts.
type LoginLog struct {
	ID          uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	SubjectKind string    `gorm:"size:8;index" json:"subject_kind"`
	SubjectID   string    `gorm:"size:40;index" json:"subject_id"`
	Username    string    `gorm:"size:64" json:"username"`
	IP          string    `gorm:"size:64;index" json:"ip"`
	UserAgent   string    `gorm:"size:255" json:"user_agent"`
	Success     bool      `json:"success"`
	Reason      string    `gorm:"size:64" json:"reason"`
	At          time.Time `gorm:"index" json:"at"`
}

// TelegramBindCode is a one-time code used to bind a Telegram account.
type TelegramBindCode struct {
	Base
	SubjectKind string     `gorm:"size:8" json:"subject_kind"`
	SubjectID   string     `gorm:"size:40;index" json:"subject_id"`
	CodeHash    string     `gorm:"size:64;uniqueIndex" json:"-"`
	ExpiresAt   time.Time  `json:"expires_at"`
	UsedAt      *time.Time `json:"used_at"`
}

func (TelegramBindCode) IDPrefix() string { return "tgb" }

// UserInvite is a single-use sign-up link created by an administrator: the
// invited person opens it and picks their own user name, email and password.
// The token is stored encrypted (the link can be copied again) and hashed
// (lookup).
type UserInvite struct {
	Base
	TokenHash string        `gorm:"size:64;uniqueIndex" json:"-"`
	Token     secret.String `json:"-"`
	ExpiresAt time.Time     `gorm:"index" json:"expires_at"`
	CreatedBy string        `gorm:"size:40" json:"created_by"`
	UsedAt    *time.Time    `json:"used_at"`
	UserID    *string       `gorm:"size:40;index" json:"user_id"`
	Remark    string        `gorm:"size:255" json:"remark"`
}

func (UserInvite) IDPrefix() string { return "inv" }
