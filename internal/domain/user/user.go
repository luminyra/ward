package user

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/veto"
)

// Status says whether a user may sign in.
type Status string

const (
	Active   Status = "active"
	Disabled Status = "disabled"
)

// User is the aggregate root. A user belongs to a pool, whose apps share
// its accounts.
type User struct {
	id           uuid.UUID
	poolID       uuid.UUID
	claims       []Claim
	displayName  string
	picture      Picture
	passwordHash string
	// passwordTemporary marks a password that someone gave the user.
	passwordTemporary bool
	// usernameChosenAt is when the user last chose their username, or nil if
	// they never did: they have none, or one that the operator or ward gave
	// them.
	usernameChosenAt *time.Time
	status           Status
	// disabled is why a disabled user is, and until when.
	disabled  Disabling
	createdAt time.Time
}

// MaxDisableReason is the most characters there are in Disabling.Reason.
const MaxDisableReason = 500

// Disabling is why a user is disabled, and until when. The zero value gives
// no reason and lasts until Enable.
type Disabling struct {
	// Reason is the operator's, which the apps of the user are told.
	Reason string
	// Until is when the user is to be enabled again, or zero.
	Until time.Time
}

// NewDisabling returns a Disabling that begins now and ends later, if it does.
func NewDisabling(reason string, until, now time.Time) (Disabling, error) {
	reason = strings.TrimSpace(reason)
	return Disabling{Reason: reason, Until: until.UTC().Truncate(time.Second)}, veto.All(
		veto.Field("reason", reason, veto.MaxRunes(MaxDisableReason), veto.Printable),
		veto.Field("end_time", until, veto.NewRule("FUTURE", "must be in the future", func(t time.Time) bool { return t.IsZero() || t.After(now) })),
	)
}

// Claim is an identifier a user holds.
type Claim struct {
	Identifier
	// VerifiedAt is when the user proved the identifier theirs, or nil.
	VerifiedAt *time.Time
}

// ParseID parses a user ID. A malformed one names no user.
func ParseID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.UUID{}, ErrNotFound
	}
	return id, nil
}

// Register creates an active user of the pool, named by id, which they chose
// and is not yet verified. passwordHash is the hasher's encoding of a valid
// Password.
func Register(userID, poolID uuid.UUID, id Identifier, displayName, passwordHash string, now time.Time) (*User, error) {
	if passwordHash == "" {
		return nil, errors.New("user: missing password hash")
	}
	u, err := create(userID, poolID, []Claim{{Identifier: id}}, displayName, passwordHash, now)
	if err == nil && id.Kind() == UsernameKind {
		u.choseUsername(now)
	}
	return u, err
}

// Import creates an active user brought from elsewhere, with the identifiers
// that claims holds. passwordHash is empty for a user without a password, who
// sets one by resetting it.
func Import(userID, poolID uuid.UUID, claims []Claim, displayName, passwordHash string, now time.Time) (*User, error) {
	return create(userID, poolID, claims, displayName, passwordHash, now)
}

func create(userID, poolID uuid.UUID, claims []Claim, displayName, passwordHash string, now time.Time) (*User, error) {
	displayName, err := parseDisplayName(displayName)
	if err != nil {
		return nil, err
	}
	u := &User{id: userID, poolID: poolID, displayName: displayName, passwordHash: passwordHash, status: Active, createdAt: now}
	for _, c := range claims {
		u.claim(c)
	}
	if len(u.claims) == 0 {
		return nil, errors.New("user: missing identifier")
	}
	return u, nil
}

// claim sets the identifier of c's kind, keeping the claims in the order of
// Kinds. A zero identifier is ignored.
func (u *User) claim(c Claim) {
	if c.IsZero() {
		return
	}
	// A new slice, so that a copy taken before stays as it was.
	claims := slices.DeleteFunc(slices.Clone(u.claims), func(held Claim) bool { return held.Kind() == c.Kind() })
	claims = append(claims, c.clone())
	slices.SortFunc(claims, func(a, b Claim) int {
		return cmp.Compare(slices.Index(Kinds, a.Kind()), slices.Index(Kinds, b.Kind()))
	})
	u.claims = claims
}

func (u *User) claimOf(kind Kind) Claim {
	for _, c := range u.claims {
		if c.Kind() == kind {
			return c
		}
	}
	return Claim{}
}

func parseDisplayName(s string) (string, error) {
	s = strings.TrimSpace(s)
	return s, veto.Field("display_name", s, veto.MaxRunes(100), veto.Printable)
}

// Restore rebuilds a stored user without validating it. Only repositories
// call it.
func Restore(userID, poolID uuid.UUID, claims []Claim, displayName, passwordHash string, status Status, createdAt time.Time) *User {
	u := &User{id: userID, poolID: poolID, displayName: displayName, passwordHash: passwordHash, status: status, createdAt: createdAt}
	for _, c := range claims {
		u.claim(c)
	}
	return u
}

// CanSignIn reports whether the user may start a session.
func (u *User) CanSignIn() bool { return u.status == Active }

// EmailVerified reports whether the user proved they own the address.
func (u *User) EmailVerified() bool { return u.claimOf(EmailKind).VerifiedAt != nil }

// PhoneVerified reports whether the user proved they own the number.
func (u *User) PhoneVerified() bool { return u.claimOf(PhoneKind).VerifiedAt != nil }

// VerifyEmail records that the user proved they own the address. The first
// verification time is kept.
func (u *User) VerifyEmail(now time.Time) {
	if c := u.claimOf(EmailKind); !c.IsZero() && c.VerifiedAt == nil {
		c.VerifiedAt = &now
		u.claim(c)
	}
}

// ChangePassword replaces the password. passwordHash is the hasher's
// encoding of a valid Password.
func (u *User) ChangePassword(passwordHash string) error {
	if err := u.Rehash(passwordHash); err != nil {
		return err
	}
	u.passwordTemporary = false
	return nil
}

// Rehash replaces the hash of the password the user has with a stronger one.
func (u *User) Rehash(passwordHash string) error {
	if passwordHash == "" {
		return errors.New("user: missing password hash")
	}
	u.passwordHash = passwordHash
	return nil
}

// MakePasswordTemporary marks the password as one that was given to the user:
// it signs them in only to choose their own, until ChangePassword.
func (u *User) MakePasswordTemporary() { u.passwordTemporary = u.passwordHash != "" }

// PasswordTemporary reports a password that the user has yet to replace with
// one of their own.
func (u *User) PasswordTemporary() bool { return u.passwordTemporary }

// Rename sets the name the user goes by, which may be empty.
func (u *User) Rename(displayName string) error {
	name, err := parseDisplayName(displayName)
	if err != nil {
		return err
	}
	u.displayName = name
	return nil
}

// SetPicture sets where the user's picture is, as ParsePicture read it. Empty
// leaves the user without one.
func (u *User) SetPicture(p Picture) { u.picture = p }

// Prove records that the user showed id to be theirs, by entering a code sent
// to it. A password set before that proof may not be the user's own, since
// anyone can sign up with an address that is not theirs: it goes, and Prove
// reports that it did.
func (u *User) Prove(id Identifier, now time.Time) (removed bool) {
	c := u.claimOf(id.Kind())
	if c.IsZero() || c.Key() != id.Key() || c.VerifiedAt != nil {
		return false
	}
	c.VerifiedAt = &now
	u.claim(c)
	removed = u.passwordHash != ""
	u.passwordHash, u.passwordTemporary = "", false
	return removed
}

// EmailUnproven reports an account with an email address that nobody has
// proven, so that whoever made it may not own the address. Such an account
// gains no further way to sign in: it would outlast the owner of the address
// taking the account.
func (u *User) EmailUnproven() bool { return !u.Email().IsZero() && !u.EmailVerified() }

// Claimable reports an account with an email address or phone number of which
// nothing is proven: whoever proves one takes the account, so whoever made it
// may not be its owner.
func (u *User) Claimable() bool {
	return (!u.Email().IsZero() || u.Phone() != "") &&
		!slices.ContainsFunc(u.claims, func(c Claim) bool { return c.VerifiedAt != nil })
}

// SignsInByCode reports whether a code sent to id signs the account in: id is
// the account's, and either proven, or nothing on the account is, so that
// whoever proves it takes the account. An unproven identifier of an account
// that has a proven one may be someone else's by mistake.
func (u *User) SignsInByCode(id Identifier) bool {
	held, ok := u.Claim(id.Kind())
	if !ok || held.Key() != id.Key() {
		return false
	}
	return held.VerifiedAt != nil || !slices.ContainsFunc(u.claims, func(c Claim) bool { return c.VerifiedAt != nil })
}

// HasPassword reports whether the user has a password to sign in with.
func (u *User) HasPassword() bool { return u.passwordHash != "" }

// ChangePhone moves the account to a number the user proved they hold, or
// gives it its first. It fails with ErrEmailUnverified as EmailUnproven
// describes.
func (u *User) ChangePhone(phone Identifier, now time.Time) error {
	if phone.Kind() != PhoneKind {
		return errors.New("user: not a phone number")
	}
	if u.EmailUnproven() {
		return ErrEmailUnverified
	}
	u.claim(Claim{Identifier: phone, VerifiedAt: &now})
	return nil
}

// ChangeEmail moves the account to an address the user proved they own, or
// gives it its first.
func (u *User) ChangeEmail(email Email, now time.Time) {
	u.claim(Claim{Identifier: email.Identifier(), VerifiedAt: &now})
}

// SetUsername sets the username that the user chose, within the policy of
// their pool. It fails with an *UsernameChangedRecentlyError before
// NextUsernameChange, and with ErrUsernameReserved. The username they have is no
// change. The same one in another case is, but they may keep it even if it is
// reserved by now.
func (u *User) SetUsername(username Identifier, policy UsernamePolicy, now time.Time) error {
	if username.Kind() != UsernameKind {
		return errors.New("user: not a username")
	}
	held := u.claimOf(UsernameKind)
	if held.Identifier == username {
		return nil
	}
	if next := u.NextUsernameChange(policy); now.Before(next) {
		return &UsernameChangedRecentlyError{Next: next}
	}
	if held.Key() != username.Key() && policy.Reserves(username) {
		return ErrUsernameReserved
	}
	u.claim(Claim{Identifier: username})
	u.choseUsername(now)
	return nil
}

// choseUsername starts the time until the next change, in whole seconds, so
// that the user is told the same time in every place.
func (u *User) choseUsername(now time.Time) {
	u.usernameChosenAt = new(now.Truncate(time.Second))
}

// NextUsernameChange is when the policy lets the user change their username
// again, which may be past, or the zero time if nothing makes them wait. A
// username they did not choose themselves does not.
func (u *User) NextUsernameChange(policy UsernamePolicy) time.Time {
	if policy.ChangeInterval == 0 || u.usernameChosenAt == nil {
		return time.Time{}
	}
	return u.usernameChosenAt.Add(policy.ChangeInterval)
}

// UsernameChosenAt is when the user last chose their username, or nil if they
// never did.
func (u *User) UsernameChosenAt() *time.Time { return u.usernameChosenAt }

// RestoreUsernameChosenAt sets UsernameChosenAt. Only repositories call it.
func (u *User) RestoreUsernameChosenAt(at *time.Time) { u.usernameChosenAt = at }

// Disable stops the user signing in. Of a user who is disabled already, it
// changes why and until when.
func (u *User) Disable(d Disabling) { u.status, u.disabled = Disabled, d }

// Enable lets a disabled user sign in again.
func (u *User) Enable() { u.status, u.disabled = Active, Disabling{} }

// Disabling is why a disabled user is, and until when. It is zero for any
// other.
func (u *User) Disabling() Disabling { return u.disabled }

// DueToBeEnabled reports a disabled user whose Disabling is over at now.
func (u *User) DueToBeEnabled(now time.Time) bool {
	return u.status == Disabled && !u.disabled.Until.IsZero() && !now.Before(u.disabled.Until)
}

func (u *User) ID() uuid.UUID     { return u.id }
func (u *User) PoolID() uuid.UUID { return u.poolID }
func (c Claim) clone() Claim {
	if c.VerifiedAt != nil {
		c.VerifiedAt = new(*c.VerifiedAt)
	}
	return c
}

func (u *User) Claims() []Claim {
	out := slices.Clone(u.claims)
	for i, c := range out {
		out[i] = c.clone()
	}
	return out
}
func (u *User) DisplayName() string  { return u.displayName }
func (u *User) Picture() Picture     { return u.picture }
func (u *User) PasswordHash() string { return u.passwordHash }
func (u *User) Status() Status       { return u.status }
func (u *User) CreatedAt() time.Time { return u.createdAt }

// Claim returns what the user holds of the kind, if anything.
func (u *User) Claim(kind Kind) (Claim, bool) {
	c := u.claimOf(kind)
	return c.clone(), !c.IsZero()
}

// Email is the user's address, zero for one who has none.
func (u *User) Email() Email { return Email{address: u.claimOf(EmailKind).String()} }

// Username is the name the user signs in with, or "".
func (u *User) Username() string { return u.claimOf(UsernameKind).String() }

// Phone is the user's number, or "".
func (u *User) Phone() string { return u.claimOf(PhoneKind).String() }

// Handle is the identifier the account is best known by: the first it holds
// in the order of Kinds.
func (u *User) Handle() Identifier {
	if len(u.claims) == 0 {
		return Identifier{}
	}
	return u.claims[0].Identifier
}
