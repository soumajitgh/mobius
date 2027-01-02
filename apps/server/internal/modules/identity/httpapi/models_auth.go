package httpapi

import (
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
)

type AuthSessionPath struct {
	SessionID string `path:"sessionId" format:"uuid" doc:"UUID of the connected device session."`
}

type InstanceStatus struct {
	Initialized bool `json:"initialized"`
}

type SetupInput struct {
	Email                string `json:"email" format:"email" maxLength:"254" example:"ada@example.com"`
	Name                 string `json:"name" minLength:"2" maxLength:"100" example:"Ada Lovelace"`
	Password             string `json:"password" minLength:"8" maxLength:"128" example:"correct horse battery"`
	PasswordConfirmation string `json:"password_confirmation" minLength:"8" maxLength:"128" example:"correct horse battery"`
}

type LoginInput struct {
	Email    string `json:"email" format:"email" maxLength:"254" example:"ada@example.com"`
	Password string `json:"password" minLength:"8" maxLength:"128" example:"correct horse battery"`
}

type PairInput struct {
	Code string `json:"code" minLength:"1" maxLength:"32" example:"ABCD2345"`
}

type RefreshInput struct {
	RefreshToken string `json:"refresh_token" minLength:"1" example:"YOUR_REFRESH_TOKEN"`
}

type TokenPair struct {
	AccessToken  string `json:"access_token"`
	ExpiresIn    int    `json:"expires_in" minimum:"1" doc:"Lifetime of access_token in seconds."`
	RefreshToken string `json:"refresh_token"`
}

type ChangePasswordInput struct {
	Password string `json:"password" minLength:"8" maxLength:"128" example:"correct horse battery"`
}

type UpdateCurrentAuthSessionInput struct {
	Model string `json:"model" minLength:"1" maxLength:"80" example:"Pixel 9 Pro"`
}

type RecoveryVerifyInput struct {
	SecretToken string `json:"secret_token" minLength:"1" example:"YOUR_SERVER_SECRET"`
}

type RecoveryTicket struct {
	ExpiresIn     int    `json:"expires_in" doc:"Lifetime of the recovery token in seconds."`
	RecoveryToken string `json:"recovery_token"`
}

type RecoveryResetInput struct {
	Password             string `json:"password" minLength:"8" maxLength:"128" example:"correct horse battery"`
	PasswordConfirmation string `json:"password_confirmation" minLength:"8" maxLength:"128" example:"correct horse battery"`
	RecoveryToken        string `json:"recovery_token" minLength:"1" example:"YOUR_RECOVERY_TOKEN"`
}

type PairingCodeInput struct {
	Rotate *bool `json:"rotate,omitempty" example:"true" doc:"When true, invalidates any prior code for this session and issues a fresh one."`
}

type PairingCodeResponse struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
	PairUri   string    `json:"pair_uri"`
	ServerUrl string    `json:"server_url"`
}

type DeviceKind string

const (
	DeviceKindMobile DeviceKind = "mobile"
	DeviceKindWeb    DeviceKind = "web"
	DeviceKindApi    DeviceKind = "api"
)

var deviceKindValues = []DeviceKind{DeviceKindMobile, DeviceKindWeb, DeviceKindApi}

// Valid reports whether the value is a known DeviceKind.
func (v DeviceKind) Valid() bool { return slices.Contains(deviceKindValues, v) }

func (DeviceKind) Schema(r huma.Registry) *huma.Schema {
	s := httpkit.EnumSchema(deviceKindValues)
	return httpkit.NamedSchema(r, "DeviceKind", s)
}

type DeviceStatus string

const (
	DeviceStatusActive DeviceStatus = "active"
	DeviceStatusRecent DeviceStatus = "recent"
	DeviceStatusIdle   DeviceStatus = "idle"
)

var deviceStatusValues = []DeviceStatus{DeviceStatusActive, DeviceStatusRecent, DeviceStatusIdle}

// Valid reports whether the value is a known DeviceStatus.
func (v DeviceStatus) Valid() bool { return slices.Contains(deviceStatusValues, v) }

func (DeviceStatus) Schema(r huma.Registry) *huma.Schema {
	s := httpkit.EnumSchema(deviceStatusValues)
	return httpkit.NamedSchema(r, "DeviceStatus", s)
}

type Device struct {
	ActiveStreams int          `json:"active_streams" minimum:"0"`
	ClientSummary string       `json:"client_summary"`
	CreatedAt     time.Time    `json:"created_at"`
	Current       bool         `json:"current"`
	CustomName    bool         `json:"custom_name"`
	ExpiresAt     time.Time    `json:"expires_at"`
	Id            uuid.UUID    `json:"id" format:"uuid"`
	IpAddress     string       `json:"ip_address"`
	Kind          DeviceKind   `json:"kind"`
	LastAction    string       `json:"last_action"`
	LastSeenAt    time.Time    `json:"last_seen_at"`
	Model         *string      `json:"model,omitempty"`
	Name          string       `json:"name"`
	RawName       string       `json:"raw_name"`
	RequestCount  int64        `json:"request_count" minimum:"0"`
	Status        DeviceStatus `json:"status"`
	UserAgent     string       `json:"user_agent"`
}

type DeviceList struct {
	Devices []Device `json:"items"`
}

type RenameDeviceInput struct {
	Name string `json:"name" maxLength:"80" example:"Work laptop"`
}
