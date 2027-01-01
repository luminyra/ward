package app

import (
	"cmp"
	"time"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/period"
	"github.com/luminyra/ward/internal/domain/session"
)

// Rate is how many calls a limit lets through in a window. The zero Rate is
// the deployment's.
type Rate struct {
	Max    int
	Window time.Duration
}

// RatePair limits what acts on one account: from one client address, and from
// all of them together.
type RatePair struct {
	PerSource  Rate
	PerAccount Rate
}

// Set reports whether the pair is a pool's own.
func (p RatePair) Set() bool { return p != RatePair{} }

// AccountRates limit what acts on the accounts of a pool. A zero pair is the
// deployment's.
type AccountRates struct {
	// Login counts the sign-ins by password, and the passwords that signed-in
	// users enter.
	Login RatePair
	// Mail counts the emails and the one-time codes sent to one address or
	// number.
	Mail RatePair
}

// The bounds of what an operator may set. They keep a password from being
// guessed and a mailbox from being flooded, whatever the console says.
const (
	LeastLoginPerSource  = 3
	MostLoginPerSource   = 50
	LeastLoginPerAccount = 10
	MostLoginPerAccount  = 200
	LeastLoginWindow     = 30 * time.Minute

	MostMailPerSource  = 20
	MostMailPerAccount = 60
	LeastMailWindow    = 10 * time.Minute

	MostTextsPerApp = 100_000
	LeastTextWindow = time.Minute

	MostRateWindow = 24 * time.Hour
)

func checkRate(field string, r Rate, least, most int, window time.Duration) error {
	return veto.All(
		veto.Field(field+".max", r.Max, veto.Between(least, most)),
		veto.Field(field+".window", r.Window, veto.Between(window, MostRateWindow), period.WholeMinutes),
	)
}

// Validate reports every invalid field as a validation error. Both rates of a
// pair are set or neither, and one address never gets more than all do.
func (r AccountRates) Validate() error {
	var login, mail error
	if p := r.Login; p.Set() {
		login = veto.All(
			checkRate("login_per_source", p.PerSource, LeastLoginPerSource, MostLoginPerSource, LeastLoginWindow),
			checkRate("login_per_account", p.PerAccount, max(LeastLoginPerAccount, min(p.PerSource.Max, MostLoginPerAccount)), MostLoginPerAccount, LeastLoginWindow),
		)
	}
	if p := r.Mail; p.Set() {
		mail = veto.All(
			checkRate("mail_per_source", p.PerSource, 1, MostMailPerSource, LeastMailWindow),
			checkRate("mail_per_account", p.PerAccount, max(1, min(p.PerSource.Max, MostMailPerAccount)), MostMailPerAccount, LeastMailWindow),
		)
	}
	return veto.All(login, mail)
}

// Or returns r with the deployment's rates in place of what is not set.
func (r AccountRates) Or(deployment AccountRates) AccountRates {
	return AccountRates{Login: cmp.Or(r.Login, deployment.Login), Mail: cmp.Or(r.Mail, deployment.Mail)}
}

// SetAccountRates replaces the limits on what acts on an account of the app's
// pool: an account, and so its budget, is the same in every app of the pool.
func (a *App) SetAccountRates(r AccountRates) error {
	if err := r.Validate(); err != nil {
		return err
	}
	a.accountRates = r
	return nil
}

// AccountRates are those of the app's pool, zero where it sets none.
func (a *App) AccountRates() AccountRates { return a.accountRates }

// SetTextRate replaces the limit on the text messages of the app, to whatever
// numbers. The zero Rate is the deployment's.
func (a *App) SetTextRate(r Rate) error {
	if r != (Rate{}) {
		if err := checkRate("per_app", r, 1, MostTextsPerApp, LeastTextWindow); err != nil {
			return err
		}
	}
	a.textRate = r
	return nil
}

// TextRate limits the app's text messages, zero if it sets none.
func (a *App) TextRate() Rate { return a.textRate }

// Defaults are what the deployment's configuration says where apps set
// nothing.
type Defaults struct {
	Sessions session.Times
	// AccessTTL is how long access tokens last. Clients refresh a session when
	// one runs out, so no app's sessions may idle for less.
	AccessTTL time.Duration
	Accounts  AccountRates
	Texts     Rate
	// Breaches says that ward has an API to check passwords against.
	Breaches bool
}
