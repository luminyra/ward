package console

import (
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/luminyra/dock"
	"github.com/luminyra/dock/httptools"
	"github.com/luminyra/dock/prototools"
	accessv1 "github.com/luminyra/ward/api/gen/go/ward/access/v1"
	accountv1 "github.com/luminyra/ward/api/gen/go/ward/account/v1"
	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	machinev1 "github.com/luminyra/ward/api/gen/go/ward/machine/v1"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/internal/port/rpc"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// comments are those of the .proto files, which describe the arguments.
// scripts/generate.sh writes them.
//
//go:embed comments.binpb
var comments []byte

// Arguments that several operations take.
const (
	appID    = "appId"
	pageSize = "pageSize"

	pageSizeText  = "At most this many; 50 when left out, and never more than 200."
	pageTokenText = "The nextPageToken of the previous page. Leave it out for the first."
	userText      = "The user's ID, a UUID, from list_users."
	appText       = "The app's ID, a UUID, from list_apps."
)

// Services are ward's services as tools. Each method has one, or a reason in
// Exclude to have none.
func Services() []prototools.Service {
	return []prototools.Service{appService(), userAdminService(), accessService(), machineService(), accountService(), userService(), sessionService()}
}

// Tools are the operations of Deck's pages of ward.
func Tools() ([]httptools.Tool, error) {
	var tools []httptools.Tool
	var problems []error
	for _, s := range Services() {
		made, err := s.Tools()
		if err != nil {
			problems = append(problems, err)
			continue
		}
		// The methods of an app's backend are the operator's for the app that
		// a header names.
		if name := s.Descriptor.Name(); name == "AccessService" || name == "MachineService" {
			for i := range made {
				if strings.HasPrefix(made[i].Route, "GET /v1/me/") {
					continue // the operator's own
				}
				if err := actForApp(&made[i]); err != nil {
					problems = append(problems, err)
				}
			}
		}
		tools = append(tools, made...)
	}
	return tools, errors.Join(problems...)
}

// actForApp has a tool take the app to act for.
func actForApp(t *httptools.Tool) error {
	properties, ok := t.Input["properties"].(map[string]any)
	required, _ := t.Input["required"].([]string)
	if !ok || properties[appID] != nil {
		return fmt.Errorf("console: %s cannot take another %s", t.Name, appID)
	}
	properties[appID] = dock.String().Describe("The app to act for: its ID, a UUID, from list_apps. Organizations are those of its pool, and roles and machines its own.")
	t.Input["required"] = append([]string{appID}, required...)
	t.Params[appID] = httptools.Param{In: httptools.InHeader, Name: rpc.ForAppHeader}
	return nil
}

func service(file protoreflect.FileDescriptor, name protoreflect.Name, methods map[string]prototools.Method, exclude map[string]string) prototools.Service {
	return prototools.Service{Descriptor: file.Services().ByName(name), Comments: comments, Methods: methods, Exclude: exclude}
}

// fields describe arguments in place of their comments.
type fields = map[string]string

// read, write and destroy describe an operation by what it does to ward, with
// the arguments that it needs beside those in its path.
func read(description string) prototools.Method {
	return prototools.Method{Annotations: httptools.Read(), Description: description}
}

func write(description string, required ...string) prototools.Method {
	return prototools.Method{Annotations: httptools.Write(), Description: description, Required: required}
}

func destroy(description string, required ...string) prototools.Method {
	return prototools.Method{Annotations: httptools.Destroy(), Description: description, Required: required}
}

// with describes some arguments of m anew.
func with(m prototools.Method, f fields) prototools.Method {
	m.Fields = f
	return m
}

// paged describes a list that comes in pages.
func paged(description string, more fields) prototools.Method {
	f := fields{pageSize: pageSizeText, "pageToken": pageTokenText}
	maps.Copy(f, more)
	return with(read(description+" An answer with a nextPageToken has more: ask again with it as pageToken."), f)
}

// my names a method of the caller's own account, apart from those of an app's
// users.
func my(name string, m prototools.Method) prototools.Method {
	m.Name = name
	return m
}

func appService() prototools.Service {
	app := func(f fields) fields {
		out := fields{appID: appText}
		maps.Copy(out, f)
		return out
	}
	const replaces = " It replaces the whole setting: read it with get_app first."
	const pool = " It holds in every app with the same poolId."
	return service(appv1.File_ward_app_v1_app_proto, "AppService", map[string]prototools.Method{
		"CreateApp": with(write("Creates an app, with no allowed origins, redirect URIs or keys, and returns it with its appId. By default anyone may then sign up with an email address: set closeSignUp to keep it closed.", "name"), fields{
			"name":           "What users see on the login page and in emails.",
			"shareUsersWith": "The ID of an app whose users the new one shares: an account of either signs in to both, which cannot be changed later. The new app takes its admission, username and password policies. Leave it out for users of its own.",
			"closeSignUp":    "Starts with sign-up closed: accounts come from an operator alone until set_sign_up opens it.",
		}),
		"ListApps": read("Lists every app, oldest first, with all of its settings. Use get_app to read one that you know."),
		"GetApp":   with(read("Reads an app with its settings: how its users sign up and in, its policies, origins, redirect URIs and providers. Secret keys, webhooks and mail templates have lists of their own."), app(nil)),
		"RenameApp": with(write("Changes the app's name, which users see on the login page and in emails.", "name"), app(fields{
			"name": "The new name.",
		})),
		"DeleteApp": with(destroy("Deletes an app for good, with its sessions, machines, keys and webhooks, and with its users unless another app shares them. This cannot be undone. Other services hear of it and delete what they keep of the app. Ward refuses it for the app of its own console, with CONSOLE_APP.", "confirmName"), app(fields{
			"confirmName": "The app's name, exactly as get_app has it.",
		})),
		"RemoveAppIcon": with(destroy("Removes the app's icon, which is then shown by the first letters of its name. The image is gone: only Deck can upload another one."), app(nil)),
		"ListAppEvents": paged("Lists what operators did to an app, newest first: who set or removed its icon and who made or revoked its secret keys, when, and with which client. An empty userId is the holder of the admin token.", app(nil)),

		"SetSignUp": with(write("Sets with which kinds of identifier a new account may be made, and who may sign up. No identifiers close sign-up by email, username and phone. Existing accounts sign in as before."+replaces, "identifiers"), app(fields{
			"identifiers": "Any of email, username and phone, or an empty list to close sign-up. username needs sign-in by password, and phone needs sign-in by code and an SMS service.",
			"admission":   "open, invite_only or closed, or left out to keep what is. closed also stops new accounts through providers. It holds in every app with the same poolId. invite_only needs an invitation key in ward's configuration for each of them that takes sign-ups.",
		})),
		"SetSignIn": with(write("Sets the ways users may sign in: password, code or both. Without password, those who have no address or number to send a code to can no longer sign in. Sign-in by code also makes accounts for new addresses and numbers of the kinds that the app signs up."+replaces, "methods"), app(fields{
			"methods": "password, code or both. code sends one-time codes by email or text.",
		})),
		"SetAllowedOrigins": with(write("Sets the origins of web pages that may call ward for the app. Pages of an origin that is left out can no longer sign users in or refresh their tokens."+replaces, "allowedOrigins"), app(fields{
			"allowedOrigins": "All of them, such as https://app.example.com, without a path.",
		})),
		"SetRedirectURIs": with(write("Sets where ward's login page may send users back to, which makes the app an OpenID Connect client whose client_id is its appId. Signing in with a URI that is left out fails from then on, and without any the app cannot use the login page."+replaces, "redirectUris", "postLogoutRedirectUris"), app(fields{
			"redirectUris":           "At most 20: https URLs, http ones on a loopback address, whose port a request may change, or URIs of an app's own scheme with a dot, such as com.example.app:/callback. A request must match one exactly.",
			"postLogoutRedirectUris": "Where a browser may go after signing out, in the same form.",
		})),
		"SetEmailLinks": with(write("Sets the pages of the app that ward's emails link to, each with a token query parameter. All three are replaced: send the others as get_app has them.", "verifyEmailUrl", "resetPasswordUrl", "changeEmailUrl"), app(fields{
			"verifyEmailUrl":   "The page that confirms an email address. Empty uses ward's own page, if the app signs its users in at ward's login page, and sends no such email otherwise.",
			"resetPasswordUrl": "The page that sets a new password. Empty works as for verifyEmailUrl.",
			"changeEmailUrl":   "The page that confirms a new email address. Empty works as for verifyEmailUrl.",
		})),
		"SetPictureURL": with(write("Sets the address that turns a user's picture, when it is a storage key, into a URL for OpenID Connect clients.", "pictureUrl"), app(fields{
			"pictureUrl": "An https URL with {key} once in its path or query, such as https://cdn.example.com/{key}, or empty to clear it.",
		})),
		"SetPasskeys": with(write("Lets users sign in with passkeys of a domain, or turns passkeys off with an empty rpId. Passkeys belong to their domain: those made for another one stop working until it is set again."+replaces, "rpId", "origins"), app(fields{
			"rpId":    "The domain of the app's web pages, such as example.com, or localhost. Empty turns passkeys off.",
			"origins": "Web origins on the domain or below it that may use them, or an empty list for https://rpId and the allowed origins on it. Android apps add their android:apk-key-hash:... origins.",
		})),
		"SetDeviceLogin": with(write("Turns signing in by approval on another device, such as by scanning a code, on or off. The app needs pages of its own for it. Turning it off also ends the sign-ins that wait.", "enabled"), app(fields{
			"enabled": "Whether users may sign in that way.",
		})),
		"SetLoginPolicy": with(write("Sets what a sign-in does to the sessions that the user has open already, by platform, and how many sessions a user may have. It acts at each sign-in from then on."+replaces, "platformRules", "maxSessions"), app(fields{
			"platformRules": "The rule of each platform that has one. Platforms that are left out allow any number of sessions. Conflict replace ends the earlier session on that platform, and reject refuses the new sign-in.",
			"maxSessions":   "At most this many open sessions for a user, up to 1000, beyond which the least recently used end. Zero is no limit.",
		})),

		"SetPasswordPolicy": with(write("Sets the rules for new passwords. Passwords that users have are not affected."+pool, "minLength"), app(fields{
			"minLength":   "The least number of characters, from 8 to 64. Zero sets the default, 10.",
			"breachCheck": "Whether to refuse passwords known from data breaches. Left out, ward does so if it can. True fails unless passwordPolicy.breachCheckAvailable of the app is true.",
		})),
		"SetUsernamePolicy": with(write("Sets how users may choose usernames."+pool+replaces, "changeInterval", "hold", "reserved", "givenPrefix"), app(fields{
			"changeInterval": "The least time between a user's choice of a username and their next, in whole seconds such as 2592000s, up to 3650 days. 0s is no limit.",
			"hold":           "How long nobody else can take a username that its owner changed or deleted, in whole seconds, up to 3650 days. 0s frees those that are held at once.",
			"reserved":       "All usernames that users cannot choose, at most 1000, in any case. Whoever has one keeps it.",
			"givenPrefix":    "Accounts without a username, the existing ones too, get this and eight random letters and digits: at most 16 letters, digits, dots, hyphens or underscores, starting with a letter. Empty gives none, and takes none away.",
		})),
		"SetAccountRates": with(write("Limits how often an account may be signed in to, and how often one address or number is sent emails and codes. The two login rates are set together, and so are the two mail rates: a pair that is left out returns to ward's configuration, so send the one that is to stay."+pool), app(fields{
			"loginPerSource":  "Sign-ins by password to one account from one client address: 3 to 50 in 1800s to 86400s.",
			"loginPerAccount": "Sign-ins by password to one account from everywhere: 10 to 200 in 1800s to 86400s, and no fewer than loginPerSource.",
			"mailPerSource":   "Emails and codes to one address or number, asked for from one client address: 1 to 20 in 600s to 86400s.",
			"mailPerAccount":  "Emails and codes to one address or number, asked for from everywhere: up to 60 in 600s to 86400s, and no fewer than mailPerSource.",
		})),
		"SetSessionPolicy": with(write("Sets how long the app's sessions last, both times together. Without them they return to ward's configuration. A shorter lifetime also holds for open sessions, which end when they are next refreshed."), app(fields{
			"idle":     "How long a session lasts without being used, in whole minutes written as seconds, such as 604800s: from an hour to 365 days.",
			"lifetime": "How long a session lasts at most, from its sign-in: from idle to 365 days.",
		})),
		"SetCodePolicy": with(write("Sets how the app's one-time codes by email and text work, for the codes sent from then on.", "lifetime", "maxAttempts"), app(fields{
			"lifetime":    "How long a code works, in whole minutes written as seconds, from 60s to 1800s. 0s sets the default, 600s.",
			"maxAttempts": "How many times one code may be tried, from 3 to 10. Zero sets the default, 5.",
		})),
		"SetDeviceLoginLifetime": with(write("Sets how long a sign-in waits for its approval on another device. set_device_login turns such sign-ins on or off.", "lifetime"), app(fields{
			"lifetime": "In whole minutes written as seconds, from 60s to 600s. 0s sets the default, 180s.",
		})),
		"SetTextRate": with(write("Limits how many text messages the app may cause, to whatever numbers, which keeps their cost in bounds. Without perApp it returns to ward's configuration."), app(fields{
			"perApp": "1 to 100000 in 60s to 86400s.",
		})),

		"SetIdentityProvider": with(write("Lets users sign in with an OpenID Provider such as Google or Apple, or with WeChat, or replaces the provider of the same ID. Ward never tells the secrets it has, so replacing one takes them again. At the provider, register the redirect URI <ward's issuer>/oauth2/callback.", "provider"), app(fields{
			"provider":         "The provider. An OpenID Provider needs id, name, issuer and clientId; WeChat needs id, name, kind wechat and wechat.",
			"clientSecret":     "The secret that the provider gave the client. Leave it out for Apple and WeChat.",
			"teamId":           "Apple only: the developer team.",
			"keyId":            "Apple only: the ID of the key for Sign in with Apple.",
			"privateKey":       "Apple only: the key itself, the PEM PKCS #8 file that Apple gives.",
			"wechatOpenSecret": "WeChat only: the AppSecret of the website app, wechat.openAppId.",
			"wechatMpSecret":   "WeChat only: the AppSecret of the Official Account, wechat.mpAppId.",
		})),
		"RemoveIdentityProvider": with(destroy("Stops users signing in with a provider. Those who have no other way to sign in are locked out. Their accounts stay, and so do their connections, which work again if the provider is added back with the same ID.", "providerId"), app(fields{
			"providerId": "The provider's id in identityProviders of get_app, such as google.",
		})),

		"ListMailTemplates": with(read("Lists what each of the app's emails says, and whether the wording is the app's own or ward's."), app(nil)),
		"SetMailTemplate": with(write("Words one of the app's emails anew, for every language. Ward tries the template with sample values and refuses one that does not work.", "subject", "text"), app(fields{
			"name":    "The email, as list_mail_templates names it, such as verify_email or reset_password.",
			"subject": "At most 200 characters, with the placeholders {{.AppName}} and {{.To}}, and without {{.Link}} and {{.Code}}.",
			"text":    "Plain text of at most 10000 characters. Placeholders are {{.AppName}} and {{.To}}, {{.Link}} and {{.LinkHours}} in emails with a link, {{.Code}} and {{.CodeMinutes}} in verification_code, and {{.NewEmail}} in those about a change of address. An email with a link must have {{.Link}}, and verification_code {{.Code}}.",
		})),
		"ResetMailTemplate": with(destroy("Returns one of the app's emails to ward's wording. The app's own wording is lost."), app(fields{
			"name": "The email, as list_mail_templates names it.",
		})),

		"ListSecretKeys": with(read("Lists the secret keys of the app's backends, revoked ones included: how each ends, what it may do and since when. The keys themselves are not kept."), app(nil)),
		"CreateSecretKey": with(write("Makes a secret key with which a backend calls ward for the app. The answer is the only place that shows it, as secret: hand it over and keep it out of web pages and apps. A full key of the console's own app can make anyone an operator of ward.", "readOnly"), app(fields{
			"readOnly": "True for a key that only looks users, roles and organizations up. False for a full one, which also signs users in and changes them and their roles.",
		})),
		"RevokeSecretKey": with(destroy("Revokes a secret key. Whatever uses it stops working at once, and it cannot be brought back. Revoking it again is no error."), app(fields{
			"keyId": "The keyId from list_secret_keys.",
		})),

		"ListWebhooks": with(read("Lists the webhooks that the app's events are posted to, oldest first, without their secrets."), app(nil)),
		"GetWebhook": with(read("Reads one webhook of the app, without its secret."), app(fields{
			"webhookId": "The webhookId from list_webhooks.",
		})),
		"CreateWebhook": with(write("Subscribes an address to the app's events. The answer is the only place that shows the secret that signs them. Nothing is sent unless enabled is true. An app may have 20.", "url"), app(fields{
			"url":         "An https URL, or an http one that only a private network can reach.",
			"eventTypes":  "The types to send, each a type such as session.ended or a prefix such as session.*. Leave it out for every type.",
			"description": "A note for operators.",
			"enabled":     "Whether events are sent from the start. Left out, none are until update_webhook enables it.",
		})),
		"UpdateWebhook": with(write("Changes a webhook: the fields given, leaving the others. Disabling it drops what waits to be sent."), app(fields{
			"webhookId":   "The webhookId from list_webhooks.",
			"url":         "An https URL, or an http one that only a private network can reach.",
			"eventTypes":  "Replaces the types, as its patterns. An empty list of patterns takes every type.",
			"description": "A note for operators.",
			"enabled":     "Whether events are sent to it.",
		})),
		"RotateWebhookSecret": with(write("Makes a new secret for a webhook and returns it, which only this answer does. For a day events are signed with both, so that the receiver can switch; then the old secret stops signing. Rotating again within the day ends the older one at once."), app(fields{
			"webhookId": "The webhookId from list_webhooks.",
		})),
		"DeleteWebhook": with(destroy("Deletes a webhook for good, and drops the events that wait to be sent to it."), app(fields{
			"webhookId": "The webhookId from list_webhooks.",
		})),
	}, map[string]string{
		"SetAppIcon": "uploads an image, which a model has no file to take from",
	})
}

func userAdminService() prototools.Service {
	user := func(f fields) fields {
		out := fields{appID: appText, "userId": userText}
		maps.Copy(out, f)
		return out
	}
	const shared = " Apps with the same poolId share the account."
	return service(userv1.File_ward_user_v1_user_proto, "UserAdminService", map[string]prototools.Method{
		"ListUsers": paged("Lists an app's users, oldest first, or finds one by their whole email address, username or phone number.", fields{
			appID:        appText,
			"identifier": "The whole email address, username or phone number of one user, in any case. Ward does not search for parts of it or for names.",
		}),
		"GetAppUser": with(read("Reads a user of an app: their name, what they sign in with, and whether they are disabled, why and until when."), user(nil)),
		"CreateUser": with(write("Creates an account, and sends no mail: tell the user yourself how to sign in. It needs an email, username or phone. One with a username alone also needs a password. An identifier that is in use is refused with EMAIL_TAKEN, USERNAME_TAKEN or PHONE_TAKEN."+shared), fields{
			appID:           appText,
			"email":         "Their email address, which they sign in with.",
			"displayName":   "What they are called, such as in emails.",
			"username":      "3 to 32 letters, digits, dots, hyphens or underscores, starting with a letter.",
			"emailVerified": "Whether the address is already known to be the user's. Until it is, they confirm it by mail.",
			"password":      "Their first password, by the app's rules. Leave it out for a user who signs in by a code or a provider, or resets it by mail.",
			"passwordHash":  "Instead of password, the hash that another system stored: an Argon2id PHC string or a bcrypt hash.",
			"identities":    "Accounts at the app's providers that sign in to this one, for users moved from another system.",
			"picture":       "An https URL or a storage key that the app understands.",
		}),
		"UpdateAppUser": with(write("Changes a user's name or picture, such as to take one down: the fields given, leaving the others."+shared), user(fields{
			"displayName": "The new name, or empty to clear it.",
			"picture":     "An https URL or a storage key that the app understands, or empty to clear it.",
		})),
		"DisableUser": with(destroy("Signs a user out everywhere and keeps them from signing in, until enable_user or endTime. Of a user who is disabled already, it replaces the reason and the end. Ward refuses it for its last administrator."+shared), user(fields{
			"reason":  "Why, at most 500 characters. Operators and the app's backend see it.",
			"endTime": "When ward enables the user by itself, such as 2027-03-01T00:00:00Z. Left out, they stay disabled until enable_user.",
		})),
		"EnableUser": with(write("Lets a disabled user sign in again. Their earlier sessions stay ended."), user(nil)),
		"DeleteUser": with(destroy("Deletes a user and their sessions and machines for good, in every app with the same poolId. This cannot be undone: disable_user keeps the account. Ward refuses it for its last administrator."), user(nil)),
		"SetPassword": with(destroy("Gives a user a new password in place of theirs, for one who cannot reset it by mail. It signs them out everywhere, voids the links they were mailed and mails them a notice."+shared, "password"), user(fields{
			"password": "The new password, by the app's rules. Tell it to the user yourself.",
		})),
		"ResetFactors": with(destroy("Removes a user's authenticator, passkeys and connected providers, for one who lost their devices. They then sign in with a password or a code alone, and those who have neither cannot. Make sure that the request is really theirs. Their sessions stay."+shared), user(nil)),

		"ListAppUserIdentities": with(read("Lists the accounts at providers, such as Google or WeChat, that sign in to a user, oldest first."), user(nil)),
		"ListUserEvents":        paged("Lists what happened to a user's account, newest first: sign-ins, failures and changes, each with its address and client. One whose userAgent starts with \"mcp \" was made by an AI client for whoever it works for.", user(nil)),

		"ListReportCases": paged("Lists the users of an app whom others reported, the latest first: the cases that wait to be settled, or with settled those that were.", fields{
			appID:     appText,
			"settled": "True for the settled cases instead of the open ones.",
			"userId":  "Only the cases about this user.",
		}),
		"GetReportCase": with(read("Reads a case: who was reported, how often and for what, and how it was settled. list_case_reports has what each reporter wrote."), fields{
			appID: appText, "caseId": "The caseId from list_report_cases.",
		}),
		"ListCaseReports": paged("Lists the reports of a case, the latest first: who reported the user, for what, and their note.", fields{
			appID: appText, "caseId": "The caseId from list_report_cases.",
		}),
		"SettleReportCase": with(write("Closes a case and tells the app's backend. It does nothing to the user, whom disable_user disables. A closed case cannot be reopened: one settled otherwise is refused with REPORT_CASE_SETTLED.", "upheld"), fields{
			appID: appText, "caseId": "The caseId from list_report_cases.",
			"upheld": "True if the reports are right, false to dismiss them.",
			"reason": "Why, at most 500 characters. It is needed to uphold, and the app's backend is told.",
		}),
	}, map[string]string{
		"ImportIdentity": "moves users from another system, which Deck does not offer; create_user takes identities",
	})
}

func accessService() prototools.Service {
	const id = "organizationId"
	organization := fields{id: "The organizationId from list_organizations."}
	member := func(f fields) fields {
		out := fields{id: organization[id], "userId": "The user's ID, a UUID, from list_users, or from list_members."}
		maps.Copy(out, f)
		return out
	}
	const roles = "Each 1 to 64 lowercase letters, digits and _.:- and at most 20 of them. What a role allows is up to the app."
	return service(accessv1.File_ward_access_v1_access_proto, "AccessService", map[string]prototools.Method{
		"ListOrganizations": paged("Lists the organizations of an app's users, oldest first. Apps with the same poolId share them.", nil),
		"GetOrganization":   with(read("Reads an organization. list_members has who belongs to it."), organization),
		"CreateOrganization": with(write("Creates an organization, without members.", "name"), fields{
			"name": "1 to 100 printable characters.",
		}),
		"RenameOrganization": with(write("Changes an organization's name.", "name"), fields{
			id: organization[id], "name": "1 to 100 printable characters.",
		}),
		"DeleteOrganization": with(destroy("Deletes an organization with its memberships for good, in every app with the same poolId. The members keep their accounts, and its machines stay without an organization."), organization),
		"ListMembers":        paged("Lists the members of an organization with their roles in it. get_app_user tells who a userId is.", organization),
		"SetMember": with(write("Adds a user to an organization, or gives a member these roles in place of all that they have in it.", "roles"), member(fields{
			"roles": "All roles that the user is to have in the organization, or an empty list for a member without any. " + roles,
		})),
		"RemoveMember":        with(destroy("Removes a user from an organization, with their roles in it. They keep their account."), member(nil)),
		"ListMyOrganizations": read("Lists the organizations that the operator's own account belongs to, with their roles there. This client speaks for the one that was picked when it signed in, or for none: to work for another, as with the credentials in coffer, the operator signs the client in again and picks it."),
		"GetAccess":           with(read("Reads a user's roles in the app, and the organizations they belong to with their roles there."), fields{"userId": userText}),
		"SetRoles": with(write("Gives a user these roles in the app in place of all that they have: read those with get_access first. In the console's own app the role ward.admin makes an operator of ward, and other roles are those of the other services. Taking a role away works at once at ward, and elsewhere when the user's access token is renewed. Ward refuses to leave itself without an administrator.", "roles"), fields{
			"userId": userText,
			"roles":  "All roles that the user is to have, or an empty list for none. " + roles,
		}),
	}, map[string]string{
		"ListUsersWithRoles": "is for services that look up whom to tell of something, and Deck has no page of it",
		"GetCallingKey":      "tells a secret key what it is, and operators have none",
	})
}

func machineService() prototools.Service {
	const id, machineText = "machineId", "The machineId, machine_ and a UUID, from list_machines."
	const roles = "Each 1 to 64 lowercase letters, digits and _.:- and at most 20 of them."
	machine := fields{id: machineText}
	return service(machinev1.File_ward_machine_v1_machine_proto, "MachineService", map[string]prototools.Method{
		"ListMachines": paged("Lists an app's machines, oldest first, with their roles, scopes and keys. Machines are programs, such as agents and bots, that sign in to the app as themselves.", fields{
			"ownerUserId": "Only the machines of this user.",
		}),
		"GetMachine": with(read("Reads a machine with its roles, scopes and keys, and when each key was last used."), machine),
		"CreateMachine": with(write("Creates a machine. It cannot sign in yet: give it a key with add_machine_key, or a code from create_enrollment_code with which it registers its own. Its kind, owner and organization cannot be changed later.", "kind", "displayName"), fields{
			"kind":              "What it is in the app's words, such as agent, bot or executor: 1 to 32 lowercase letters, digits, _ or -, starting with a letter.",
			"displayName":       "1 to 100 printable characters.",
			"ownerUserId":       "The user it belongs to, who may disable or delete it, and with whose account it is deleted. Leave it out for the app itself.",
			"organizationId":    "The organization it acts in, from list_organizations, or left out for none.",
			"roles":             "Its roles in the app. " + roles,
			"organizationRoles": "Its roles in its organization, only with organizationId. " + roles,
			"scopes":            "What its tokens may carry, at most 20 OAuth scopes.",
		}),
		"UpdateMachine": with(write("Gives a machine this name, and these roles and scopes in place of all that it has: read them with get_machine first. They hold for the tokens it gets from then on.", "displayName", "roles", "organizationRoles", "scopes"), fields{
			id:                  machineText,
			"displayName":       "1 to 100 printable characters.",
			"roles":             "All roles that it is to have in the app, or an empty list for none. " + roles,
			"organizationRoles": "All roles that it is to have in its organization, or an empty list for none.",
			"scopes":            "All scopes that its tokens may carry, at most 20, or an empty list for none.",
		}),
		"DisableMachine": with(destroy("Stops a machine getting tokens until enable_machine. Those it has work until they expire, by default within 15 minutes."), machine),
		"EnableMachine":  with(write("Lets a disabled machine get tokens again."), machine),
		"DeleteMachine":  with(destroy("Deletes a machine for good, with its keys and record. Tokens it has work until they expire, by default within 15 minutes."), machine),
		"AddMachineKey": with(write("Registers a public key that the machine signs in with. A machine has at most 10.", "publicKey"), fields{
			id:           machineText,
			"publicKey":  "A PEM PUBLIC KEY block, or a JWK as JSON: P-256, Ed25519, or RSA of 2048 to 4096 bits. Never the private key, which stays with the machine.",
			"name":       "Such as the host that it runs on, at most 100 characters.",
			"expireTime": "When the key stops working, such as 2027-12-31T23:59:59Z. Left out, it does not.",
		}),
		"DeleteMachineKey": with(destroy("Removes a key. The machine can no longer sign in with it."), fields{
			id: machineText, "keyId": "The keyId from get_machine.",
		}),
		"CreateEnrollmentCode": with(write("Makes a code with which the machine registers a key of its own, once, until it expires. Only this answer shows it, and it voids the machine's earlier code."), machine),
		"ListMachineEvents":    paged("Lists what happened to a machine, newest first: keys, changes and rejected tokens, each with its address and client.", machine),
	}, map[string]string{
		"EnrollMachine":      "is called by the machine, with its code and key",
		"ListMyMachines":     "is for an app's user; list_machines takes an owner",
		"DisableMyMachine":   "is for an app's user; disable_machine does it",
		"DeleteMyMachine":    "is for an app's user; delete_machine does it",
		"DeleteMyMachineKey": "is for an app's user; delete_machine_key does it",
	})
}

// accountService is the operator's own account, of Deck's page for it.
func accountService() prototools.Service {
	const own = "The operator's own password. Ask the operator for it. Leave it out if the account has none."
	return service(accountv1.File_ward_account_v1_account_proto, "AccountService", map[string]prototools.Method{
		"GetProfile": my("get_my_profile", read("Reads the account that this client is signed in with: the operator's own.")),
		"ListEvents": my("list_my_events", paged("Lists what happened to the operator's own account, newest first.", nil)),
		"ListSessions": my("list_my_sessions",
			read("Lists where the operator's own account is signed in, oldest first. The session with current is this client's.")),
		"RevokeSession": my("revoke_my_session", with(destroy("Signs one session of the operator's own account out. That of this client ends its access too."), fields{
			"sessionId": "The sessionId from list_my_sessions.",
		})),
		"RevokeAllSessions": my("revoke_all_my_sessions", destroy("Signs the operator's own account out everywhere, this client and Deck included. It does not touch other users.")),
		"ChangePassword": my("change_my_password", with(destroy("Changes the password of the operator's own account, ends its other sessions and mails a notice. set_password is for other users.", "currentPassword", "newPassword"), fields{
			"currentPassword": "The password in use. Ask the operator for it.",
			"newPassword":     "The new password, by the app's rules.",
		})),
		"GetFactors": my("get_my_factors", read("Reads whether the operator's own account asks for an authenticator code when signing in, and how many recovery codes are left.")),
		"EnrollTotp": my("enroll_my_totp", with(write("Makes a secret for an authenticator app, for the operator's own account. Signing in asks for nothing new until confirm_my_totp takes a code of it, within 10 minutes."), fields{
			"password": own,
		})),
		"ConfirmTotp": my("confirm_my_totp", with(write("Turns two-factor authentication on for the operator's own account, and ends its other sessions. Only this answer shows the recovery codes: hand them to the operator.", "code"), fields{
			"code": "The code that the operator's authenticator app shows for the secret of enroll_my_totp.",
		})),
		"DisableTotp": my("disable_my_totp", with(destroy("Turns two-factor authentication off for the operator's own account, with its recovery codes. reset_factors is for other users."), fields{
			"password": own,
		})),
	}, excluded("Deck's page of the operator's own account does not have it",
		"UpdateProfile", "SetUsername", "ClaimDeviceLogin", "ApproveDeviceLogin", "RefuseDeviceLogin", "ChangePhone", "ConfirmPhoneChange",
		"ChangeEmail", "ConfirmOwnEmailChange", "DeleteAccount", "RegenerateRecoveryCodes", "ListPasskeys", "BeginPasskeyRegistration",
		"CreatePasskey", "DeletePasskey", "ListIdentities", "DeleteIdentity", "SetPushToken"))
}

func userService() prototools.Service {
	out := excluded("is for people who sign up or recover an account",
		"Register", "GetAccountRules", "VerifyEmail", "ResendVerificationEmail", "RequestPasswordReset", "ResetPassword", "ConfirmEmailChange")
	maps.Copy(out, excluded("is for an app's backend; UserAdminService has the operator's", "GetUser", "UpdateUser", "ListUserIdentities"))
	maps.Copy(out, excluded("is for an app's backend, and Deck does not call it", "ListPushTargets", "UnregisterPushToken", "ReportUser"))
	return service(userv1.File_ward_user_v1_user_proto, "UserService", nil, out)
}

func sessionService() prototools.Service {
	return service(sessionv1.File_ward_session_v1_session_proto, "SessionService", nil, excluded("signs a person in or out, which the MCP client does by OAuth",
		"Login", "SendCode", "SignInWithCode", "VerifyFactor", "BeginPasskey", "SignInWithPasskey", "BeginDeviceLogin", "GetDeviceLogin",
		"SignInWithDevice", "CancelDeviceLogin", "Refresh", "Logout"))
}

func excluded(reason string, methods ...string) map[string]string {
	out := make(map[string]string, len(methods))
	for _, name := range methods {
		out[name] = reason
	}
	return out
}
