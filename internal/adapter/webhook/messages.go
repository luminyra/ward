package webhook

import (
	"context"
	"encoding/json"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/ward/event"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/machine"
	"github.com/luminyra/ward/internal/domain/report"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/writ"
)

// Pools finds the apps that share a pool of users.
type Pools interface {
	AppsOfPool(ctx context.Context, poolID uuid.UUID) ([]uuid.UUID, error)
}

// Mapper returns the usecase.Mapper of ward's domain events: each becomes a
// message on Topic for each app that hears of it, which [Publisher] turns
// into webhooks and NATS messages. A user's news goes to every app of their
// pool, found in pools in the transaction of the change, and is keyed by
// the user, as is that of their sessions, so that it arrives at an app in
// the order it happened. A machine's goes to its app, keyed by the machine, and
// that of reports to the app they were made in, keyed by who was reported.
// An app that was deleted is told of itself. The other events stay inside ward.
func Mapper(pools Pools) func(context.Context, writ.Event) ([]dove.Message, error) {
	return func(ctx context.Context, e writ.Event) ([]dove.Message, error) {
		switch e := e.(type) {
		case *user.Changed:
			apps, err := pools.AppsOfPool(ctx, e.PoolID)
			if err != nil {
				return nil, err
			}
			who := userOf(e.User)
			if event.Type(e.EventName()) == event.UserDeleted {
				who = event.User{UserID: who.UserID} // Who is gone leaves nothing behind in streams and logs.
			}
			msgs := make([]dove.Message, len(apps))
			for i, appID := range apps {
				if msgs[i], err = message(e, appID, who.UserID, event.UserData{AppID: appID.String(), UserID: who.UserID, User: who}); err != nil {
					return nil, err
				}
			}
			return msgs, nil
		case *session.Ended:
			d := e.Device
			m, err := message(e, e.AppID, e.UserID.String(), event.SessionData{
				AppID: e.AppID.String(), UserID: e.UserID.String(), SessionID: e.Aggregate,
				Reason: event.Reason(e.Reason), EndTime: e.EndedAt.UTC(),
				Device: event.Device{DeviceID: d.ID, Platform: string(d.Platform), Name: d.Name, Model: d.Model, AppVersion: d.AppVersion},
			})
			return []dove.Message{m}, err
		case *session.PushTokensChanged:
			providers := make([]string, len(e.Providers))
			for i, p := range e.Providers {
				providers[i] = string(p)
			}
			m, err := message(e, e.AppID, e.UserID.String(), event.PushTokensData{
				AppID: e.AppID.String(), UserID: e.UserID.String(), SessionID: e.SessionID.String(), Providers: providers,
			})
			return []dove.Message{m}, err
		case *machine.Changed:
			m, err := message(e, e.AppID, e.Machine.PublicID, event.MachineData{AppID: e.AppID.String(), UserID: e.Machine.PublicID, Machine: machineOf(e.Machine)})
			return []dove.Message{m}, err
		case *report.Created:
			r := e.Report
			m, err := message(e, e.AppID, e.UserID.String(), event.ReportData{
				AppID: e.AppID.String(), UserID: e.UserID.String(), CaseID: e.CaseID.String(), ReportID: r.ID.String(),
				ReporterID: r.ReporterID.String(), Kind: r.Kind, CreateTime: r.At.UTC(),
			})
			return []dove.Message{m}, err
		case *report.Settled:
			c, s := e.Case, e.Case.Settlement
			d := event.ReportSettledData{
				AppID: c.AppID.String(), UserID: c.UserID.String(), CaseID: c.ID.String(),
				Resolution: event.Dismissed, Reason: s.Reason, ReportCount: c.Reports(), SettleTime: s.At.UTC(),
			}
			if s.Upheld {
				d.Resolution = event.Upheld
			}
			m, err := message(e, c.AppID, d.UserID, d)
			return []dove.Message{m}, err
		case *app.Deleted:
			m, err := message(e, e.AppID, e.AppID.String(), event.AppData{AppID: e.AppID.String()})
			return []dove.Message{m}, err
		}
		return nil, nil
	}
}

// message returns the message that stages the event e for the app, keyed by
// key, with data in the body.
func message[D any](e writ.Event, appID uuid.UUID, key string, data D) (dove.Message, error) {
	kind := event.Type(e.EventName())
	body, err := json.Marshal(event.Message[D]{Type: kind, Timestamp: e.OccurredAt().UTC(), Data: data})
	if err != nil {
		return dove.Message{}, err
	}
	return dove.Message{
		Topic: Topic, Key: key, Payload: body,
		Headers: map[string]string{appHeader: appID.String(), typeHeader: string(kind)},
	}, nil
}

// userOf is what an app sees of a user.
func userOf(u user.Snapshot) event.User {
	return event.User{
		UserID: u.ID.String(), Email: u.Email, EmailVerified: u.EmailVerified, Username: u.Username,
		DisplayName: u.DisplayName, Picture: string(u.Picture), Disabled: u.Disabled,
		DisableReason: u.Disabling.Reason, DisableEndTime: u.Disabling.Until,
	}
}

// machineOf is what an app sees of a machine.
func machineOf(m machine.Snapshot) event.Machine {
	out := event.Machine{MachineID: m.PublicID, Kind: m.Kind, DisplayName: m.Name, Disabled: m.Disabled}
	if m.OwnerID != (uuid.UUID{}) {
		out.OwnerUserID = m.OwnerID.String()
	}
	if m.OrgID != (uuid.UUID{}) {
		out.OrganizationID = m.OrgID.String()
	}
	return out
}
