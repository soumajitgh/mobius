// Package push keeps the devices that receive an account's notifications
// and delivers session notifications to them through Expo's push service.
// Notifications name the session and what happened, never conversation
// content, since they pass through Apple's and Google's services.
package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// NotificationKind classifies a push notification.
type NotificationKind string

const (
	KindApproval   NotificationKind = "approval"
	KindTurnEnded  NotificationKind = "turn_ended"
	KindTurnFailed NotificationKind = "turn_failed"
)

// Notification describes a push notification to deliver to an owner's devices.
type Notification struct {
	OwnerID   uuid.UUID
	ProjectID string
	SessionID string
	Kind      NotificationKind
	Title     string
	Body      string
}

// ExpoURL is Expo's push API.
const ExpoURL = "https://exp.host/--/api/v2/push/send"

const (
	maxToken = 512
	// maxDevices bounds one account's devices; the oldest go first.
	maxDevices  = 20
	queueSize   = 256
	sendTimeout = 15 * time.Second
)

// ErrInvalid reports a token or platform the store does not accept.
var ErrInvalid = errors.New("invalid push device")

// Devices stores push tokens by account.
type Devices struct {
	db  *gorm.DB
	now func() time.Time
}

func NewDevices(db *gorm.DB) *Devices { return &Devices{db: db, now: time.Now} }

type pushDeviceRecord struct {
	Token     string `gorm:"column:token;primaryKey"`
	OwnerID   string `gorm:"column:owner_id"`
	Platform  string `gorm:"column:platform"`
	CreatedAt string `gorm:"column:created_at"`
	UpdatedAt string `gorm:"column:updated_at"`
}

func (pushDeviceRecord) TableName() string { return "push_devices" }

// Register adds or refreshes the device's token for the owner. A token
// registered by another account moves to this one: the device signed in
// again.
func (d *Devices) Register(ctx context.Context, owner uuid.UUID, token, platform string) error {
	if !validToken(token) || (platform != "ios" && platform != "android") {
		return ErrInvalid
	}
	now := database.FormatTimestamp(d.now())
	return d.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		rec := pushDeviceRecord{
			Token:     token,
			OwnerID:   owner.String(),
			Platform:  platform,
			CreatedAt: now,
			UpdatedAt: now,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "token"}},
			DoUpdates: clause.AssignmentColumns([]string{"owner_id", "platform", "updated_at"}),
		}).Create(&rec).Error; err != nil {
			return err
		}
		keep := tx.Model(&pushDeviceRecord{}).
			Select("token").
			Where("owner_id = ?", owner.String()).
			Order("updated_at DESC").
			Limit(maxDevices)
		return tx.Where("owner_id = ? AND token NOT IN (?)", owner.String(), keep).
			Delete(&pushDeviceRecord{}).Error
	})
}

// Unregister removes the owner's token; an unknown token is ignored.
func (d *Devices) Unregister(ctx context.Context, owner uuid.UUID, token string) error {
	return d.db.WithContext(ctx).
		Where("owner_id = ? AND token = ?", owner.String(), token).
		Delete(&pushDeviceRecord{}).Error
}

func (d *Devices) tokens(ctx context.Context, owner uuid.UUID) ([]string, error) {
	var out []string
	err := d.db.WithContext(ctx).
		Model(&pushDeviceRecord{}).
		Where("owner_id = ?", owner.String()).
		Order("token").
		Pluck("token", &out).Error
	return out, err
}

func (d *Devices) forget(ctx context.Context, token string) error {
	return d.db.WithContext(ctx).
		Where("token = ?", token).
		Delete(&pushDeviceRecord{}).Error
}

// validToken accepts Expo push tokens, which are short and printable.
func validToken(token string) bool {
	if token == "" || len(token) > maxToken {
		return false
	}
	for _, r := range token {
		if r < 0x21 || r > 0x7e {
			return false
		}
	}
	return true
}

// Expo sends notifications through Expo's push API in the background.
type Expo struct {
	devices *Devices
	url     string
	client  *http.Client
	logger  *zap.SugaredLogger

	queue chan Notification
	wg    sync.WaitGroup
	stop  context.CancelFunc
}

// NewExpo starts the sender; url is ExpoURL outside tests. Close stops it.
func NewExpo(ctx context.Context, devices *Devices, url string, logger *zap.SugaredLogger) *Expo {
	ctx, stop := context.WithCancel(ctx)
	e := &Expo{devices: devices, url: url, client: &http.Client{Timeout: sendTimeout}, logger: logger, queue: make(chan Notification, queueSize), stop: stop}
	e.wg.Add(1)
	go e.run(ctx)
	return e
}

// Notify queues the notification; it drops it when the queue is full.
func (e *Expo) Notify(n Notification) {
	select {
	case e.queue <- n:
	default:
		e.logger.Warnw("push queue full; dropped a notification", "session", n.SessionID)
	}
}

// Close stops the sender; queued notifications are dropped.
func (e *Expo) Close() {
	e.stop()
	e.wg.Wait()
}

func (e *Expo) run(ctx context.Context) {
	defer e.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case n := <-e.queue:
			if err := e.send(ctx, n); err != nil && ctx.Err() == nil {
				e.logger.Warnw("send push notification", "session", n.SessionID, "error", err)
			}
		}
	}
}

type expoMessage struct {
	To       string            `json:"to"`
	Title    string            `json:"title"`
	Body     string            `json:"body"`
	Sound    string            `json:"sound,omitempty"`
	Priority string            `json:"priority,omitempty"`
	Data     map[string]string `json:"data"`
}

type expoTicket struct {
	Status  string `json:"status"`
	Details struct {
		Error string `json:"error"`
	} `json:"details"`
}

func (e *Expo) send(ctx context.Context, n Notification) error {
	tokens, err := e.devices.tokens(ctx, n.OwnerID)
	if err != nil || len(tokens) == 0 {
		return err
	}
	title := n.Title
	if title == "" {
		title = "Mobius"
	}
	messages := make([]expoMessage, 0, len(tokens))
	for _, token := range tokens {
		m := expoMessage{To: token, Title: title, Body: n.Body, Data: map[string]string{
			"project_id": n.ProjectID, "session_id": n.SessionID, "kind": string(n.Kind),
		}}
		if n.Kind == KindApproval {
			m.Sound, m.Priority = "default", "high"
		}
		messages = append(messages, m)
	}
	body, err := json.Marshal(messages)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("push service answered %s", resp.Status)
	}
	var result struct {
		Data []expoTicket `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return err
	}
	var problems []string
	for i, ticket := range result.Data {
		if ticket.Status == "ok" || i >= len(tokens) {
			continue
		}
		if ticket.Details.Error == "DeviceNotRegistered" {
			// The app was removed or its token changed.
			if err := e.devices.forget(ctx, tokens[i]); err != nil {
				return err
			}
			continue
		}
		problems = append(problems, ticket.Details.Error)
	}
	if len(problems) > 0 {
		return fmt.Errorf("push service refused messages: %s", strings.Join(problems, ", "))
	}
	return nil
}
