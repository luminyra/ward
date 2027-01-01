package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

type appPO struct {
	ID     uuid.UUID `db:"id,pk"`
	PoolID uuid.UUID `db:"pool_id"`
	// SignIn is the ways to sign in, and SignUp the kinds a new account may be
	// made with, both comma-separated.
	SignIn    string `db:"sign_in"`
	Admission string `db:"admission"`
	// The username policy, in seconds, and its reserved names
	// comma-separated.
	UsernameChangeInterval int64  `db:"username_change_interval"`
	UsernameHold           int64  `db:"username_hold"`
	ReservedUsernames      string `db:"reserved_usernames"`
	GivenUsernamePrefix    string `db:"given_username_prefix"`
	MinPasswordLength      int    `db:"min_password_length"`
	BreachCheck            bool   `db:"breach_check"`
	// AccountRates is a JSON object of ratesPO.
	AccountRates string `db:"account_rates"`
	// The app's own times, in seconds, and limits, zero where it sets none.
	SessionIdle         int64 `db:"session_idle"`
	SessionLifetime     int64 `db:"session_lifetime"`
	CodeLifetime        int64 `db:"code_lifetime"`
	CodeMaxAttempts     int   `db:"code_max_attempts"`
	DeviceLoginLifetime int64 `db:"device_login_lifetime"`
	TextRateMax         int   `db:"text_rate_max"`
	TextRateWindow      int64 `db:"text_rate_window"`

	DeviceLogin bool `db:"device_login"`

	SignUp           string `db:"sign_up"`
	Name             string `db:"name"`
	VerifyEmailURL   string `db:"verify_email_url"`
	ResetPasswordURL string `db:"reset_password_url"`
	ChangeEmailURL   string `db:"change_email_url"`
	// PlatformRules is a JSON object of each platform's conflict rule.
	PlatformRules string `db:"platform_rules"`
	MaxSessions   int    `db:"max_sessions"`
	// PasskeyOrigins is comma-separated.
	PasskeyRPID    string `db:"passkey_rp_id"`
	PasskeyOrigins string `db:"passkey_origins"`
	// The redirect URIs are space-separated.
	RedirectURIs           string `db:"redirect_uris"`
	PostLogoutRedirectURIs string `db:"post_logout_redirect_uris"`
	// Providers is a JSON array of providerPO.
	Providers  string    `db:"providers"`
	PictureURL string    `db:"picture_url"`
	Icon       string    `db:"icon"`
	CreatedAt  time.Time `db:"created_at"`
}

type providerPO struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Kind         string `json:"kind,omitempty"`
	Issuer       string `json:"issuer"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret,omitempty"`
	TeamID       string `json:"team_id,omitempty"`
	KeyID        string `json:"key_id,omitempty"`
	PrivateKey   string `json:"private_key,omitempty"`
	// Those of a WeChat provider.
	WeChatOpenAppID  string `json:"wechat_open_app_id,omitempty"`
	WeChatOpenSecret string `json:"wechat_open_secret,omitempty"`
	WeChatMPAppID    string `json:"wechat_mp_app_id,omitempty"`
	WeChatMPSecret   string `json:"wechat_mp_secret,omitempty"`
	WeChatMPScope    string `json:"wechat_mp_scope,omitempty"`
	WeChatSignUp     bool   `json:"wechat_sign_up,omitempty"`
	TakePicture      bool   `json:"take_picture,omitempty"`
}

func newProviderPO(p app.Provider) providerPO {
	return providerPO{
		ID: p.ID, Name: p.Name, Kind: p.Kind, Issuer: p.Issuer, ClientID: p.ClientID, ClientSecret: p.ClientSecret,
		TeamID: p.TeamID, KeyID: p.KeyID, PrivateKey: p.PrivateKey,
		WeChatOpenAppID: p.WeChat.Open.AppID, WeChatOpenSecret: p.WeChat.Open.Secret,
		WeChatMPAppID: p.WeChat.MP.AppID, WeChatMPSecret: p.WeChat.MP.Secret, WeChatMPScope: p.WeChat.MPScope,
		WeChatSignUp: p.WeChat.SignUp, TakePicture: p.TakePicture,
	}
}

func (po providerPO) toDomain() app.Provider {
	return app.Provider{
		ID: po.ID, Name: po.Name, Kind: po.Kind, Issuer: po.Issuer, ClientID: po.ClientID, ClientSecret: po.ClientSecret,
		TeamID: po.TeamID, KeyID: po.KeyID, PrivateKey: po.PrivateKey,
		WeChat: app.WeChatApps{
			Open:    app.WeChatApp{AppID: po.WeChatOpenAppID, Secret: po.WeChatOpenSecret},
			MP:      app.WeChatApp{AppID: po.WeChatMPAppID, Secret: po.WeChatMPSecret},
			MPScope: po.WeChatMPScope, SignUp: po.WeChatSignUp,
		},
		TakePicture: po.TakePicture,
	}
}

func newAppPO(a *app.App) (appPO, error) {
	links, policy, usernames := a.EmailLinks(), a.LoginPolicy(), a.UsernamePolicy()
	rules := make(map[session.Platform]session.Conflict, len(policy.Rules))
	for _, r := range policy.Rules {
		rules[r.Platform] = r.Conflict
	}
	encoded, err := json.Marshal(rules)
	if err != nil {
		return appPO{}, err
	}
	providers := make([]providerPO, 0, len(a.Providers()))
	for _, p := range a.Providers() {
		providers = append(providers, newProviderPO(p))
	}
	stored, err := json.Marshal(providers) //nolint:gosec // ward signs users in with these secrets, so it keeps them.
	if err != nil {
		return appPO{}, err
	}
	rates, err := json.Marshal(newRatesPO(a.AccountRates()))
	if err != nil {
		return appPO{}, err
	}
	times, codes, texts := a.SessionTimes(), a.CodePolicy(), a.TextRate()
	return appPO{
		Providers: string(stored), PictureURL: string(a.PictureURL()), Icon: a.Icon(),
		ID: a.ID(), PoolID: a.PoolID(), SignIn: join(a.SignIn()), SignUp: join(a.SignUp()), Admission: a.Admission(), Name: a.Name(), VerifyEmailURL: string(links.VerifyEmail),
		ResetPasswordURL: string(links.ResetPassword), ChangeEmailURL: string(links.ChangeEmail), CreatedAt: a.CreatedAt(),
		UsernameChangeInterval: int64(usernames.ChangeInterval / time.Second), UsernameHold: int64(usernames.Hold / time.Second),
		ReservedUsernames: strings.Join(usernames.Reserved, ","), GivenUsernamePrefix: usernames.GivenPrefix, MinPasswordLength: a.PasswordPolicy().MinLength,
		BreachCheck: !a.PasswordPolicy().AllowBreached, AccountRates: string(rates),
		SessionIdle: seconds(times.Idle), SessionLifetime: seconds(times.Lifetime),
		CodeLifetime: seconds(codes.Lifetime), CodeMaxAttempts: codes.MaxAttempts, DeviceLoginLifetime: seconds(a.DeviceLoginLifetime()),
		TextRateMax: texts.Max, TextRateWindow: seconds(texts.Window),
		DeviceLogin:   a.DeviceLogin(),
		PlatformRules: string(encoded), MaxSessions: policy.MaxSessions,
		PasskeyRPID: a.Passkeys().RPID, PasskeyOrigins: strings.Join(a.Passkeys().Origins, ","),
		RedirectURIs: strings.Join(a.Redirects().URIs, " "), PostLogoutRedirectURIs: strings.Join(a.Redirects().PostLogoutURIs, " "),
	}, nil
}

func (po appPO) usernamePolicy() user.UsernamePolicy {
	p := user.UsernamePolicy{
		ChangeInterval: time.Duration(po.UsernameChangeInterval) * time.Second, Hold: time.Duration(po.UsernameHold) * time.Second,
		GivenPrefix: po.GivenUsernamePrefix,
	}
	if po.ReservedUsernames != "" {
		p.Reserved = split[string](po.ReservedUsernames)
	}
	return p
}

func (po appPO) passwordPolicy() user.PasswordPolicy {
	return user.PasswordPolicy{MinLength: po.MinPasswordLength, AllowBreached: !po.BreachCheck}
}

func seconds(d time.Duration) int64         { return int64(d / time.Second) }
func ofSeconds(seconds int64) time.Duration { return time.Duration(seconds) * time.Second }

// ratePO is an app.Rate, its window in seconds.
type ratePO struct {
	Max    int   `json:"max"`
	Window int64 `json:"window"`
}

// ratesPO leaves out the rates that a pool does not set.
type ratesPO struct {
	LoginPerSource  ratePO `json:"login_per_source,omitzero"`
	LoginPerAccount ratePO `json:"login_per_account,omitzero"`
	MailPerSource   ratePO `json:"mail_per_source,omitzero"`
	MailPerAccount  ratePO `json:"mail_per_account,omitzero"`
}

func newRatesPO(r app.AccountRates) ratesPO {
	po := func(r app.Rate) ratePO { return ratePO{Max: r.Max, Window: seconds(r.Window)} }
	return ratesPO{
		LoginPerSource: po(r.Login.PerSource), LoginPerAccount: po(r.Login.PerAccount),
		MailPerSource: po(r.Mail.PerSource), MailPerAccount: po(r.Mail.PerAccount),
	}
}

func (po appPO) accountRates() (app.AccountRates, error) {
	var stored ratesPO
	if err := json.Unmarshal([]byte(po.AccountRates), &stored); err != nil {
		return app.AccountRates{}, err
	}
	rate := func(po ratePO) app.Rate { return app.Rate{Max: po.Max, Window: ofSeconds(po.Window)} }
	return app.AccountRates{
		Login: app.RatePair{PerSource: rate(stored.LoginPerSource), PerAccount: rate(stored.LoginPerAccount)},
		Mail:  app.RatePair{PerSource: rate(stored.MailPerSource), PerAccount: rate(stored.MailPerAccount)},
	}, nil
}

// restorePolicies gives a what po says of how its users sign in.
func (po appPO) restorePolicies(a *app.App) error {
	rates, err := po.accountRates()
	if err != nil {
		return err
	}
	return errors.Join(
		a.SetPasswordPolicy(po.passwordPolicy()),
		a.SetAccountRates(rates),
		a.SetSessionTimes(session.Times{Idle: ofSeconds(po.SessionIdle), Lifetime: ofSeconds(po.SessionLifetime)}),
		a.SetCodePolicy(challenge.Policy{Lifetime: ofSeconds(po.CodeLifetime), MaxAttempts: po.CodeMaxAttempts}),
		a.SetDeviceLoginLifetime(ofSeconds(po.DeviceLoginLifetime)),
		a.SetTextRate(app.Rate{Max: po.TextRateMax, Window: ofSeconds(po.TextRateWindow)}),
	)
}

type appOriginPO struct {
	AppID  uuid.UUID `db:"app_id,pk"`
	Origin string    `db:"origin,pk"`
}

// appTables reads and writes an app together with its origins.
type appTables struct {
	db      *cask.DB
	apps    *cask.Table[appPO]
	origins *cask.Table[appOriginPO]
}

func newAppTables(db *cask.DB) appTables {
	return appTables{db: db, apps: db.Table[appPO]("apps"), origins: db.Table[appOriginPO]("app_origins")}
}

// find loads the app that first returns, mapping no row to app.ErrNotFound.
func (t appTables) find(ctx context.Context, first func() (appPO, error)) (*app.App, error) {
	po, err := first()
	if errors.Is(err, cask.ErrNotFound) {
		return nil, app.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	origins, err := t.origins.Find(ctx, cask.Args{"app_id": po.ID})
	if err != nil {
		return nil, err
	}
	return po.toDomain(origins)
}

func (po appPO) toDomain(origins []appOriginPO) (*app.App, error) {
	allowed := make([]app.Origin, len(origins))
	for i, o := range origins {
		allowed[i] = app.Origin(o.Origin)
	}
	links := app.EmailLinks{
		VerifyEmail: app.Link(po.VerifyEmailURL), ResetPassword: app.Link(po.ResetPasswordURL),
		ChangeEmail: app.Link(po.ChangeEmailURL),
	}
	a := app.Restore(po.ID, po.Name, allowed, links, po.CreatedAt)
	a.JoinPool(po.PoolID)
	// The methods first: what an app signs up needs one of them.
	if err := a.SetSignIn(split[app.Method](po.SignIn)); err != nil {
		return nil, err
	}
	// An empty column is an app that signs no one up, such as the console.
	var signUp []user.Kind
	if po.SignUp != "" {
		signUp = split[user.Kind](po.SignUp)
	}
	if err := a.SetSignUp(signUp); err != nil {
		return nil, err
	}
	if po.Admission != "" {
		if err := a.SetAdmission(po.Admission); err != nil {
			return nil, err
		}
	}
	if err := a.SetUsernamePolicy(po.usernamePolicy()); err != nil {
		return nil, err
	}
	if err := po.restorePolicies(a); err != nil {
		return nil, err
	}
	a.SetDeviceLogin(po.DeviceLogin)
	var rules map[session.Platform]session.Conflict
	if err := json.Unmarshal([]byte(po.PlatformRules), &rules); err != nil {
		return nil, err
	}
	policy := session.LoginPolicy{MaxSessions: po.MaxSessions}
	for platform, conflict := range rules {
		policy.Rules = append(policy.Rules, session.PlatformRule{Platform: platform, Conflict: conflict})
	}
	if err := a.SetLoginPolicy(policy); err != nil {
		return nil, err
	}
	var passkeyOrigins []string
	if po.PasskeyOrigins != "" {
		passkeyOrigins = split[string](po.PasskeyOrigins)
	}
	if err := a.SetPasskeys(po.PasskeyRPID, passkeyOrigins); err != nil {
		return nil, err
	}
	redirects := app.Redirects{URIs: strings.Fields(po.RedirectURIs), PostLogoutURIs: strings.Fields(po.PostLogoutRedirectURIs)}
	if err := a.SetRedirects(redirects); err != nil {
		return nil, err
	}
	var providers []providerPO
	if err := json.Unmarshal([]byte(po.Providers), &providers); err != nil {
		return nil, err
	}
	for _, p := range providers {
		if err := a.SetProvider(p.toDomain()); err != nil {
			return nil, err
		}
	}
	if err := a.SetPictureURL(po.PictureURL); err != nil {
		return nil, err
	}
	a.SetIcon(po.Icon)
	return a, nil
}

func (t appTables) writeOrigins(ctx context.Context, a *app.App) error {
	origins := a.AllowedOrigins()
	if len(origins) == 0 {
		return nil
	}
	pos := make([]appOriginPO, len(origins))
	for i, o := range origins {
		pos[i] = appOriginPO{AppID: a.ID(), Origin: string(o)}
	}
	return t.origins.InsertAll(ctx, pos)
}

// AppRepository implements app.Repository.
type AppRepository struct{ appTables }

// NewAppRepository keeps apps and their origins in db.
func NewAppRepository(db *cask.DB) *AppRepository {
	return &AppRepository{newAppTables(db)}
}

func (r *AppRepository) Add(ctx context.Context, a *app.App) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		if err := r.enterPool(ctx, a); err != nil {
			return err
		}
		po, err := newAppPO(a)
		if err != nil {
			return err
		}
		if err := r.apps.Insert(ctx, &po); err != nil {
			return err
		}
		return r.writeOrigins(ctx, a)
	})
}

// enterPool creates a new app's own pool, or holds the one it joins, so that
// neither is it deleted nor do its policies change before the app is in it, and
// gives the app those policies. It fails with app.ErrNotFound when that pool is
// gone with its last app.
func (r *AppRepository) enterPool(ctx context.Context, a *app.App) error {
	args := cask.Args{"id": a.PoolID()}
	if a.PoolID() == a.ID() {
		_, err := r.db.Exec(ctx, `INSERT INTO pools (id) VALUES (@id)`, args)
		return err
	}
	held, err := r.db.List[poolPO](ctx, `SELECT id FROM pools WHERE id = @id FOR NO KEY UPDATE`, args)
	if err != nil {
		return err
	}
	if len(held) == 0 {
		return app.ErrNotFound
	}
	sibling, err := r.apps.First(ctx, cask.Args{"pool_id": a.PoolID()})
	if errors.Is(err, cask.ErrNotFound) {
		return app.ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := a.SetAdmission(sibling.Admission); err != nil {
		return err
	}
	if err := a.SetUsernamePolicy(sibling.usernamePolicy()); err != nil {
		return err
	}
	if err := a.SetPasswordPolicy(sibling.passwordPolicy()); err != nil {
		return err
	}
	rates, err := sibling.accountRates()
	if err != nil {
		return err
	}
	return a.SetAccountRates(rates)
}

type poolPO struct {
	ID uuid.UUID `db:"id"`
}

func (r *AppRepository) Get(ctx context.Context, id uuid.UUID) (*app.App, error) {
	return r.find(ctx, func() (appPO, error) {
		return r.apps.First(ctx, cask.Args{"id": id})
	})
}

// Update locks the app's pool, whose apps share their policies, and then its row, in
// Delete's order, so concurrent updates apply one after another. Sign-ups only
// share the pool's key, so they go on.
func (r *AppRepository) Update(ctx context.Context, id uuid.UUID, fn func(*app.App) error) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		if _, err := r.db.Exec(ctx, `SELECT 1 FROM pools WHERE id = (SELECT pool_id FROM apps WHERE id = @id) FOR NO KEY UPDATE`, cask.Args{"id": id}); err != nil {
			return err
		}
		a, err := r.find(ctx, func() (appPO, error) {
			return r.apps.First(ctx, cask.Args{"id": id}, cask.ForUpdate())
		})
		if err != nil {
			return err
		}
		if err := fn(a); err != nil {
			return err
		}
		po, err := newAppPO(a)
		if err != nil {
			return err
		}
		if err := r.apps.Update(ctx, &po, &po.SignIn, &po.SignUp, &po.Admission, &po.UsernameChangeInterval, &po.UsernameHold, &po.ReservedUsernames, &po.GivenUsernamePrefix, &po.MinPasswordLength, &po.BreachCheck, &po.AccountRates,
			&po.SessionIdle, &po.SessionLifetime, &po.CodeLifetime, &po.CodeMaxAttempts, &po.DeviceLoginLifetime, &po.TextRateMax, &po.TextRateWindow, &po.DeviceLogin, &po.Name, &po.VerifyEmailURL, &po.ResetPasswordURL, &po.ChangeEmailURL,
			&po.PlatformRules, &po.MaxSessions, &po.PasskeyRPID, &po.PasskeyOrigins, &po.RedirectURIs, &po.PostLogoutRedirectURIs,
			&po.Providers, &po.PictureURL, &po.Icon); err != nil {
			return err
		}
		if _, err := r.db.Exec(ctx, `
			UPDATE apps SET admission = p.admission, username_change_interval = p.username_change_interval,
				username_hold = p.username_hold, reserved_usernames = p.reserved_usernames, given_username_prefix = p.given_username_prefix,
				min_password_length = p.min_password_length, breach_check = p.breach_check, account_rates = p.account_rates
			FROM apps p
			WHERE p.id = @id AND apps.pool_id = p.pool_id
				AND (apps.admission, apps.username_change_interval, apps.username_hold, apps.reserved_usernames, apps.given_username_prefix, apps.min_password_length, apps.breach_check, apps.account_rates)
					<> (p.admission, p.username_change_interval, p.username_hold, p.reserved_usernames, p.given_username_prefix, p.min_password_length, p.breach_check, p.account_rates)`,
			cask.Args{"id": a.ID()}); err != nil {
			return err
		}
		if _, err := r.origins.DeleteWhere(ctx, cask.Args{"app_id": a.ID()}); err != nil {
			return err
		}
		return r.writeOrigins(ctx, a)
	})
}

// Delete locks the app's pool, so that no one signs up to it and no app joins
// it meanwhile, then the pool's users and the app. That is the order in which
// a sign-in, which holds its user while storing a session of the app, takes
// the last two. The app's sessions, origins and keys go with it. Its users go
// too, on their own as their foreign key does not cascade, unless another app
// shares them.
func (r *AppRepository) Delete(ctx context.Context, id uuid.UUID, confirm func(*app.App) error) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		args := cask.Args{"id": id}
		if _, err := r.db.Exec(ctx, `SELECT 1 FROM pools WHERE id = (SELECT pool_id FROM apps WHERE id = @id) FOR UPDATE`, args); err != nil {
			return err
		}
		if _, err := r.db.Exec(ctx, `
			SELECT 1 FROM users WHERE pool_id = (SELECT pool_id FROM apps WHERE id = @id) ORDER BY id FOR UPDATE`, args); err != nil {
			return err
		}
		a, err := r.find(ctx, func() (appPO, error) {
			return r.apps.First(ctx, args, cask.ForUpdate())
		})
		if err != nil {
			return err
		}
		if err := confirm(a); err != nil {
			return err
		}
		if err := r.apps.Delete(ctx, id); err != nil {
			return err
		}
		shared, err := r.apps.Exists(ctx, cask.Args{"pool_id": a.PoolID()})
		if err != nil || shared {
			return err
		}
		pool := cask.Args{"pool": a.PoolID()}
		if _, err := r.db.Exec(ctx, `DELETE FROM users WHERE pool_id = @pool`, pool); err != nil {
			return err
		}
		_, err = r.db.Exec(ctx, `DELETE FROM pools WHERE id = @pool`, pool)
		return err
	})
}

// join and split keep a list of names in one column.
func join[T ~string](names []T) string {
	all := make([]string, len(names))
	for i, n := range names {
		all[i] = string(n)
	}
	return strings.Join(all, ",")
}

func split[T ~string](column string) []T {
	var names []T
	for n := range strings.SplitSeq(column, ",") {
		names = append(names, T(n))
	}
	return names
}

// AppsOfPool returns the IDs of the apps that share the pool.
func (r *AppRepository) AppsOfPool(ctx context.Context, poolID uuid.UUID) ([]uuid.UUID, error) {
	pos, err := r.apps.Find(ctx, cask.Args{"pool_id": poolID}, cask.Order("id", "id"))
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(pos))
	for i, po := range pos {
		ids[i] = po.ID
	}
	return ids, nil
}

// AppReadModel implements apps.ReadModel.
type AppReadModel struct {
	appTables
	keys *cask.Table[secretKeyPO]
}

// NewAppReadModel reads apps, origins and keys from db.
func NewAppReadModel(db *cask.DB) *AppReadModel {
	return &AppReadModel{appTables: newAppTables(db), keys: db.Table[secretKeyPO]("secret_keys")}
}

func (m *AppReadModel) AppByID(ctx context.Context, id uuid.UUID) (*app.App, error) {
	return m.find(ctx, func() (appPO, error) {
		return m.apps.First(ctx, cask.Args{"id": id})
	})
}

func (m *AppReadModel) AppBySecretKey(ctx context.Context, digest app.Digest) (*app.App, error) {
	return m.find(ctx, func() (appPO, error) {
		return m.db.Get[appPO](ctx, `
			SELECT a.*
			FROM apps a JOIN secret_keys k ON k.app_id = a.id
			WHERE k.digest = @digest AND k.revoked_at IS NULL`, cask.Args{"digest": digest[:]})
	})
}

func (m *AppReadModel) AllApps(ctx context.Context) ([]*app.App, error) {
	pos, err := m.apps.Find(ctx, nil, cask.Order("created_at,id", "created_at", "id"))
	if err != nil {
		return nil, err
	}
	origins, err := m.origins.Find(ctx, nil)
	if err != nil {
		return nil, err
	}
	byApp := map[uuid.UUID][]appOriginPO{}
	for _, o := range origins {
		byApp[o.AppID] = append(byApp[o.AppID], o)
	}
	apps := make([]*app.App, len(pos))
	for i, po := range pos {
		if apps[i], err = po.toDomain(byApp[po.ID]); err != nil {
			return nil, err
		}
	}
	return apps, nil
}

func (m *AppReadModel) SecretKeysOfApp(ctx context.Context, appID uuid.UUID) ([]*app.SecretKey, error) {
	pos, err := m.keys.Find(ctx, cask.Args{"app_id": appID}, cask.Order("created_at,id", "created_at", "id"))
	if err != nil {
		return nil, err
	}
	keys := make([]*app.SecretKey, len(pos))
	for i, po := range pos {
		keys[i] = po.toDomain()
	}
	return keys, nil
}

func (m *AppReadModel) OriginAllowed(ctx context.Context, id uuid.UUID, origin app.Origin) (bool, error) {
	if id == (uuid.UUID{}) {
		return m.origins.Exists(ctx, cask.Args{"origin": string(origin)})
	}
	return m.origins.Exists(ctx, cask.Args{"app_id": id, "origin": string(origin)})
}
