package persistence

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/devicelogin"
	"github.com/luminyra/ward/internal/domain/session"
)

type deviceLoginPO struct {
	ID          uuid.UUID  `db:"id,pk"`
	AppID       uuid.UUID  `db:"app_id"`
	Method      string     `db:"method"`
	State       string     `db:"state"`
	Code        []byte     `db:"code"`
	Secret      []byte     `db:"secret"`
	DeviceID    string     `db:"device_id"`
	Platform    string     `db:"platform"`
	DeviceName  string     `db:"device_name"`
	DeviceModel string     `db:"device_model"`
	AppVersion  string     `db:"app_version"`
	IP          string     `db:"ip"`
	UserAgent   string     `db:"user_agent"`
	UserID      *uuid.UUID `db:"user_id"`
	SessionID   *uuid.UUID `db:"session_id"`
	Completion  []byte     `db:"completion"`
	Number      int        `db:"number"`
	// Numbers is comma-separated.
	Numbers   string    `db:"numbers"`
	CreatedAt time.Time `db:"created_at"`
	ExpiresAt time.Time `db:"expires_at"`
}

func newDeviceLoginPO(l *devicelogin.Login) *deviceLoginPO {
	numbers := make([]string, len(l.Numbers))
	for i, n := range l.Numbers {
		numbers[i] = strconv.Itoa(n)
	}
	po := &deviceLoginPO{
		ID: l.ID, AppID: l.AppID, Method: string(l.Method), State: string(l.State), Code: l.Code[:], Secret: l.Secret[:],
		DeviceID: l.Device.ID, Platform: string(l.Device.Platform), DeviceName: l.Device.Name, DeviceModel: l.Device.Model,
		AppVersion: l.Device.AppVersion, IP: l.Client.IP, UserAgent: l.Client.UserAgent,
		Number: l.Number, Numbers: strings.Join(numbers, ","), CreatedAt: l.CreatedAt, ExpiresAt: l.ExpiresAt,
	}
	if l.UserID != (uuid.UUID{}) {
		po.UserID = &l.UserID
	}
	if l.SessionID != (uuid.UUID{}) {
		po.SessionID = &l.SessionID
	}
	if l.Completion != (devicelogin.Digest{}) {
		po.Completion = l.Completion[:]
	}
	return po
}

func (po deviceLoginPO) toDomain() (*devicelogin.Login, error) {
	l := &devicelogin.Login{
		ID: po.ID, AppID: po.AppID, Method: devicelogin.Method(po.Method), State: devicelogin.State(po.State),
		Code: devicelogin.Digest(po.Code), Secret: devicelogin.Digest(po.Secret),
		Device: session.Device{
			ID: po.DeviceID, Platform: session.Platform(po.Platform), Name: po.DeviceName, Model: po.DeviceModel, AppVersion: po.AppVersion,
		},
		Client: activity.Client{IP: po.IP, UserAgent: po.UserAgent}, Number: po.Number, CreatedAt: po.CreatedAt, ExpiresAt: po.ExpiresAt,
	}
	if po.UserID != nil {
		l.UserID = *po.UserID
	}
	if po.SessionID != nil {
		l.SessionID = *po.SessionID
	}
	if po.Completion != nil {
		l.Completion = devicelogin.Digest(po.Completion)
	}
	if po.Numbers == "" {
		return l, nil
	}
	for s := range strings.SplitSeq(po.Numbers, ",") {
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, err
		}
		l.Numbers = append(l.Numbers, n)
	}
	return l, nil
}

// DeviceLoginRepository implements devicelogin.Repository.
type DeviceLoginRepository struct {
	db     *cask.DB
	logins *cask.Table[deviceLoginPO]
}

// NewDeviceLoginRepository keeps the sign-ins that wait for another device in
// db.
func NewDeviceLoginRepository(db *cask.DB) *DeviceLoginRepository {
	return &DeviceLoginRepository{db: db, logins: db.Table[deviceLoginPO]("device_logins")}
}

func (r *DeviceLoginRepository) Add(ctx context.Context, l *devicelogin.Login) error {
	return r.logins.Insert(ctx, newDeviceLoginPO(l))
}

func (r *DeviceLoginRepository) BySecret(ctx context.Context, secret devicelogin.Digest) (*devicelogin.Login, error) {
	return r.find(ctx, cask.Args{"secret": secret[:]})
}

func (r *DeviceLoginRepository) find(ctx context.Context, by cask.Args, opts ...cask.FindOption) (*devicelogin.Login, error) {
	po, err := r.logins.First(ctx, by, opts...)
	if errors.Is(err, cask.ErrNotFound) {
		return nil, devicelogin.ErrInvalid
	}
	if err != nil {
		return nil, err
	}
	return po.toDomain()
}

func (r *DeviceLoginRepository) UpdateBySecret(ctx context.Context, secret devicelogin.Digest, fn func(*devicelogin.Login) error) error {
	return r.update(ctx, cask.Args{"secret": secret[:]}, fn)
}

func (r *DeviceLoginRepository) UpdateByCode(ctx context.Context, code devicelogin.Digest, fn func(*devicelogin.Login) error) error {
	return r.update(ctx, cask.Args{"code": code[:]}, fn)
}

// update holds the sign-in's row while fn runs, so that of two devices with one
// secret one signs in.
func (r *DeviceLoginRepository) update(ctx context.Context, by cask.Args, fn func(*devicelogin.Login) error) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		l, err := r.find(ctx, by, cask.ForUpdate())
		if err != nil {
			return err
		}
		if err := fn(l); err != nil {
			return err
		}
		po := newDeviceLoginPO(l)
		return r.logins.Update(ctx, po, &po.State, &po.UserID, &po.SessionID, &po.Completion, &po.ExpiresAt)
	})
}

// DeleteExpired removes the sign-ins whose time is over.
func (r *DeviceLoginRepository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	res, err := r.db.Exec(ctx, `DELETE FROM device_logins WHERE expires_at <= @now`, cask.Args{"now": now})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
