package api

import (
	"net/http"
	"reflect"
	"strconv"

	"github.com/danielgtaylor/huma/v2"
)

// documentOperator describes the native Manager handlers without registering
// another runtime handler or weakening their pre-parse authentication checks.
func documentOperator(a huma.API) {
	spec := a.OpenAPI()
	if spec.Components.SecuritySchemes == nil {
		spec.Components.SecuritySchemes = map[string]*huma.SecurityScheme{}
	}
	spec.Components.SecuritySchemes["operatorSession"] = &huma.SecurityScheme{Type: "apiKey", In: "cookie", Name: "sifruno_operator", Description: "Signed and encrypted operator session. It ends after 30 minutes without a request and at 12 hours in any case; with remember (\"Keep me signed in on this device\") after 24 hours without a request and at 7 days, and only then does the cookie outlive the browser. GET /api/v1/session is not activity. HttpOnly and SameSite=Strict; Secure on TLS. Logout ends it. A session opened with a password and code, or a passkey, outlasts a panel restart: it is saved sealed in the panel's private folder; an access-key session is not saved, so a restart ends it. This is loopback access, not qualified remote production authentication or roles."}
	spec.Components.SecuritySchemes["sessionCSRF"] = &huma.SecurityScheme{Type: "apiKey", In: "header", Name: "X-CSRF-Token", Description: "Independent CSRF token from the active session response. Required together with the session cookie and exact local Origin for each mutation; login rotates it."}
	spec.Components.SecuritySchemes["apiToken"] = &huma.SecurityScheme{Type: "http", Scheme: "bearer", Description: "API token (sfr_ and 43 base64url characters), created under /api/v1/session/tokens. Sent as Authorization: Bearer <token> on loopback or the HTTPS listener. A token's scope is admin, websites, websites_sign_in or look. A look token works only on GET /api/v1/look, which another Sifruno's Servers page reads. A websites token works only on the calls the WHMCS module makes: GET /api/v1/websites/sites, GET /api/v1/websites/sites/{account_id}, GET /api/v1/websites/jobs/{id}, POST /api/v1/websites/wordpress and POST /api/v1/websites/sites/{account_id}/state, /php, /disk, /plan and /delete (exact method and path, IDs 32 lowercase hex characters); every other route refuses it with 403 token_scope. A websites_sign_in token works on those and on POST /api/v1/websites/sites/{account_id}/customer-login and /sign-in-link. An admin token is refused on GET /api/v1/look (403 token_not_look) and otherwise works only in the hosting areas /api/v1/accounts, /api/v1/server, /api/v1/services, /api/v1/sites, /api/v1/status and /api/v1/websites, and on /openapi.json, with an admin session's access there. Every other route refuses it with 403 token_not_allowed: /api/v1/session/*, backup storage set-up, restoring a website or one of its files from a backup, putting a test copy live, a website's restore drill and its export as a cPanel backup file, making, changing or deleting a plan, opening phpMyAdmin or WordPress admin for a website, the older ZIP backups' restores, removal and downloads under /api/v1/sites, any route outside those areas, and any path that is not already clean. No cookie, Origin or CSRF header; a request with both a token and the session cookie is refused (400). A wrong, expired or revoked token returns 401 invalid_token; failed attempts are rate limited like sign-ins (429 with Retry-After), while a valid token is admitted even when that limit is used up."}
	schemas := spec.Components.Schemas.Map()
	length := 43
	token := func() *huma.Schema {
		return &huma.Schema{Type: "string", MinLength: &length, MaxLength: &length, Pattern: `^[A-Za-z0-9_-]{43}$`}
	}
	access := token()
	access.WriteOnly = true
	access.Format = "password"
	access.Description = "Private server-created access key, read locally from access.key. Never log, persist in browser storage, or return it in API responses."
	usernameMin, usernameMax, passwordMin, passwordMax, codeLen, secretLen := 3, 32, 12, 256, 6, 32
	username := func() *huma.Schema {
		return &huma.Schema{Type: "string", MinLength: &usernameMin, MaxLength: &usernameMax, Pattern: `^[a-z][a-z0-9._-]{2,31}$`, Description: "Admin username."}
	}
	password := &huma.Schema{Type: "string", MinLength: &passwordMin, MaxLength: &passwordMax, WriteOnly: true, Format: "password", Description: "At least 12 characters, at most 256 bytes. Stored only as an Argon2id hash."}
	code := &huma.Schema{Type: "string", MinLength: &codeLen, MaxLength: &codeLen, Pattern: `^[0-9]{6}$`, WriteOnly: true, Description: "Current 6-digit code from the admin's authenticator app (RFC 6238, 30-second steps). Each code works once."}
	schemas["OperatorLogin"] = &huma.Schema{Type: "object", AdditionalProperties: false,
		Description: "Either the local access key alone, or an admin's username, password and code together.",
		Properties: map[string]*huma.Schema{"access_key": access, "username": username(), "password": password, "totp_code": code,
			"remember": {Type: "boolean", Description: "Keep me signed in on this device: with a username, password and code only; refused with the access key."}},
		OneOf: []*huma.Schema{{Required: []string{"access_key"}}, {Required: []string{"username", "password", "totp_code"}}}}
	sessionUser := username()
	sessionUser.Description = "Present for an admin's or a customer's session (password and code, or passkey); absent for an access-key session."
	viewAs := username()
	viewAs.Description = "The customer an admin is viewing the panel as. While set, the session has only that customer's access, and the broker records its changes as admin:<name> as customer:<customer>."
	schemas["OperatorSession"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"authenticated", "csrf_token", "expires_at"}, Properties: map[string]*huma.Schema{
		"authenticated": {Type: "boolean", Enum: []any{true}}, "csrf_token": token(), "expires_at": {Type: "string", Format: "date-time"}, "username": sessionUser,
		"role":           {Type: "string", Enum: []any{"admin", "customer"}, Description: "Who signed in, not what the session may do: admin for the access key and admins; customer for a customer's login, which reaches only its own websites. It stays admin while an admin views the panel as a customer, and the session then has only that customer's access: see view_as, and offer what routes allows."},
		"view_as":        viewAs,
		"person":         {Type: "boolean", Description: "Present and true for the session of a person a customer added: it reaches that customer's websites, and does not manage its people."},
		"reseller":       {Type: "boolean", Description: "Present and true for the session of a reseller's own login, and of an admin viewing the panel as it: GET /api/v1/session/my-customers answers it."},
		"kept_signed_in": {Type: "boolean", Description: "Present and true for a \"Keep me signed in on this device\" session."},
		"routes":         {Type: "array", Items: &huma.Schema{Type: "string"}, Description: "Present for a restricted session (a customer, or an admin viewing as one): the API routes it may use, as method and path pattern, sorted. The panel shows only what these allow; the server still checks every request, and a {account_id} route works only for the customer's own websites."},
	}}
	schemas["OperatorSetupStatus"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"admin_required"}, Properties: map[string]*huma.Schema{
		"admin_required": {Type: "boolean", Description: "True until the first admin account exists."},
	}}
	schemas["OperatorSetupBegin"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"username"}, Properties: map[string]*huma.Schema{"username": username()}}
	schemas["OperatorSetupSecret"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"secret", "otpauth_uri", "expires_at"}, Properties: map[string]*huma.Schema{
		"secret":      {Type: "string", MinLength: &secretLen, MaxLength: &secretLen, Pattern: `^[A-Z2-7]{32}$`, ReadOnly: true, Description: "Base32 authenticator secret, shown once to this session. Never log it."},
		"otpauth_uri": {Type: "string", Format: "uri", ReadOnly: true, Description: "otpauth://totp link for authenticator apps; contains the secret."},
		"expires_at":  {Type: "string", Format: "date-time", Description: "The setup must be finished within 10 minutes."},
	}}
	schemas["OperatorSetupAdmin"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"username", "password", "totp_code"}, Properties: map[string]*huma.Schema{
		"username": username(), "password": password, "totp_code": code,
	}}
	schemas["OperatorSignedOut"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"authenticated"}, Properties: map[string]*huma.Schema{"authenticated": {Type: "boolean", Enum: []any{false}}}}
	schemas["OperatorLogout"] = &huma.Schema{Type: "object", AdditionalProperties: false, Properties: map[string]*huma.Schema{}}
	idLength, inventoryMin, inventoryMax := 32, 1, 1024
	countMin, countMax := float64(0), float64(1023)
	managementID := &huma.Schema{Type: "string", MinLength: &idLength, MaxLength: &idLength, Pattern: `^[0-9a-f]{32}$`, Description: "Public session-management handle. This is not a cookie ID, access key or CSRF credential."}
	schemas["OperatorManagedSession"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"id", "created_at", "expires_at", "current", "kept_signed_in"}, Properties: map[string]*huma.Schema{
		"id": managementID, "created_at": {Type: "string", Format: "date-time"}, "expires_at": {Type: "string", Format: "date-time", Description: "The hard limit; the session ends sooner after the idle time without a request."}, "current": {Type: "boolean"}, "kept_signed_in": {Type: "boolean"},
		"username": {Type: "string", Description: "In an admin's list: the admin whose session it is. Absent for a session begun with the access key, and in a customer's own list."},
	}}
	schemas["OperatorSessionInventory"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"items", "capacity", "idle_seconds", "kept_idle_seconds"}, Properties: map[string]*huma.Schema{
		"items":    {Type: "array", MinItems: &inventoryMin, MaxItems: &inventoryMax, Items: &huma.Schema{Ref: "#/components/schemas/OperatorManagedSession"}, Description: "Unexpired sessions, newest creation first, public handle ascending on ties. Exactly one is current."},
		"capacity": {Type: "integer", Enum: []any{1024}}, "idle_seconds": {Type: "integer", Enum: []any{1800}}, "kept_idle_seconds": {Type: "integer", Enum: []any{86400}},
	}}
	schemas["OperatorSessionRevocation"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"revoked_count"}, Properties: map[string]*huma.Schema{
		"revoked_count": {Type: "integer", Minimum: &countMin, Maximum: &countMax},
	}}
	schemas["OperatorProblem"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"type", "title", "status", "detail", "error", "authenticated"}, Properties: map[string]*huma.Schema{
		"type": {Type: "string", Format: "uri"}, "title": {Type: "string"}, "status": {Type: "integer"}, "detail": {Type: "string"}, "error": {Type: "string", Pattern: `^[a-z_]+$`}, "authenticated": {Type: "boolean", Enum: []any{false}},
	}}
	ref := func(name string) *huma.Schema { return &huma.Schema{Ref: "#/components/schemas/" + name} }
	origin := func() *huma.Param {
		return &huma.Param{Name: "Origin", In: "header", Required: true, Description: "Must exactly equal the request's local scheme and Host (including port), and be allowed by the panel. Forwarded headers do not establish operator access.", Schema: &huma.Schema{Type: "string"}}
	}
	csrf := func() *huma.Param {
		return &huma.Param{Name: "X-CSRF-Token", In: "header", Required: true, Description: "Active session CSRF token; never include it in a URL or logs.", Schema: token()}
	}
	response := func(description string, schema *huma.Schema, contentType string) *huma.Response {
		return &huma.Response{Description: description, Content: map[string]*huma.MediaType{contentType: {Schema: schema}}}
	}
	problem := func(code int) *huma.Response {
		return response(http.StatusText(code)+"; fixed non-sensitive problem details", ref("OperatorProblem"), "application/problem+json")
	}
	responses := func(success string, codes ...int) map[string]*huma.Response {
		r := map[string]*huma.Response{"200": response("Confirmed local operator session result", ref(success), "application/json")}
		for _, code := range codes {
			r[httpCode(code)] = problem(code)
		}
		return r
	}
	readSecurity := []map[string][]string{{"operatorSession": {}}}
	writeSecurity := []map[string][]string{{"operatorSession": {}, "sessionCSRF": {}}}
	add := func(op *huma.Operation) {
		// Native responses bypass Huma serialization. Direct spec insertion
		// intentionally avoids runtime SchemaLinkTransformer callbacks.
		item := spec.Paths[op.Path]
		if item == nil {
			item = &huma.PathItem{}
			spec.Paths[op.Path] = item
		}
		if op.Method == http.MethodGet {
			item.Get = op
		} else {
			item.Post = op
		}
	}
	add(&huma.Operation{OperationID: "operator-login", Method: http.MethodPost, Path: "/api/v1/session/login", Summary: "Create a local operator session", Description: "On loopback, send either the access key or an admin's username, password and 6-digit code; on the HTTPS listener (--https-listen) only the admin credentials are accepted (403 local_access_required for the key). Over that listener every other API route also needs an admin session; wrong admin credentials all return 401 invalid_credentials. Strict JSON object bounded to 2048 bytes; 20-attempt burst refills one attempt per 3 seconds, and each admin account also allows 5 attempts refilling one per minute (429 with Retry-After). At most 1024 active sessions. The response sets an encrypted session cookie and returns its separate CSRF token. Invalid input never echoes the access key.", Security: []map[string][]string{}, Parameters: []*huma.Param{origin()}, RequestBody: &huma.RequestBody{Required: true, Content: map[string]*huma.MediaType{"application/json": {Schema: ref("OperatorLogin")}}}, Responses: responses("OperatorSession", 400, 401, 403, 413, 415, 429, 503)})
	sessionAnswer := responses("OperatorSession", 401, 403, 503)
	sessionAnswer["200"] = &huma.Response{Description: "The live session, or authenticated=false when nobody is signed in", Content: map[string]*huma.MediaType{"application/json": {Schema: &huma.Schema{OneOf: []*huma.Schema{ref("OperatorSession"), ref("OperatorSignedOut")}}}}}
	add(&huma.Operation{OperationID: "operator-session", Method: http.MethodGet, Path: "/api/v1/session", Summary: "Inspect the active local operator session", Description: "Nobody signed in (no session cookie, or one that is forged, ended or expired) is an answer, not an error: HTTP 200 with exactly {\"authenticated\":false} (OperatorSignedOut). 401 login_disabled is the one answer to a customer's session whose login was just turned off or removed; 403 for a request from outside.", Security: readSecurity, Responses: sessionAnswer})
	add(&huma.Operation{OperationID: "operator-logout", Method: http.MethodPost, Path: "/api/v1/session/logout", Summary: "Invalidate the active session and expire its cookie", Description: "A revoked cookie cannot be replayed. Send an empty JSON object (an empty body with application/json is also accepted).", Security: writeSecurity, Parameters: []*huma.Param{origin(), csrf()}, RequestBody: &huma.RequestBody{Required: false, Content: map[string]*huma.MediaType{"application/json": {Schema: ref("OperatorLogout")}}}, Responses: responses("OperatorSignedOut", 400, 401, 403, 413, 415, 503)})
	add(&huma.Operation{OperationID: "operator-session-inventory", Method: http.MethodGet, Path: "/api/v1/session/sessions", Summary: "List active local operator sessions", Description: "Authenticated loopback-only inventory, revalidated under the session lock. Bounded to 1024 entries, with exactly one current session. Public management handles and timestamps only; raw cookie IDs, CSRF values, access keys, IPs and device fingerprints are excluded. A restart keeps sessions opened with a password and code or a passkey, and ends access-key sessions. A customer's session gets and ends only its own login's sessions (a handle it does not manage answers 404 session_not_found); an admin viewing as a customer gets 403 admin_only.", Security: readSecurity, Responses: responses("OperatorSessionInventory", 401, 403, 503)})
	add(&huma.Operation{OperationID: "operator-setup-status", Method: http.MethodGet, Path: "/api/v1/session/setup", Summary: "Whether first-run admin setup is needed", Description: "Loopback only, no session needed. Reveals only whether an admin account exists.", Security: []map[string][]string{}, Responses: responses("OperatorSetupStatus", 403)})
	setupBody := func(name string) *huma.RequestBody {
		return &huma.RequestBody{Required: true, Content: map[string]*huma.MediaType{"application/json": {Schema: ref(name)}}}
	}
	add(&huma.Operation{OperationID: "operator-setup-totp", Method: http.MethodPost, Path: "/api/v1/session/setup/totp", Summary: "Start first-run admin setup: issue an authenticator secret", Description: "Needs an access-key session and no existing admin (409 setup_complete otherwise). The secret is kept for this session for 10 minutes; asking again replaces it.", Security: writeSecurity, Parameters: []*huma.Param{origin(), csrf()}, RequestBody: setupBody("OperatorSetupBegin"), Responses: responses("OperatorSetupSecret", 400, 401, 403, 409, 413, 415, 422, 503)})
	add(&huma.Operation{OperationID: "operator-setup-admin", Method: http.MethodPost, Path: "/api/v1/session/setup/admin", Summary: "Finish first-run setup: create the first admin", Description: "Needs the same session that received the secret, the same username, a valid password and the current code (422 invalid_password or invalid_code; 409 setup_expired). On success the current session becomes the admin's.", Security: writeSecurity, Parameters: []*huma.Param{origin(), csrf()}, RequestBody: setupBody("OperatorSetupAdmin"), Responses: responses("OperatorSession", 400, 401, 403, 409, 413, 415, 422, 503)})
	emptyBody := &huma.RequestBody{Required: true, Content: map[string]*huma.MediaType{"application/json": {Schema: ref("OperatorLogout")}}}
	add(&huma.Operation{OperationID: "operator-revoke-session", Method: http.MethodPost, Path: "/api/v1/session/sessions/{id}/revoke", Summary: "Revoke another local operator session", Description: "Send exactly an empty JSON object, bounded to 2048 bytes. Authorizing session is rechecked under the same lock as deletion. A revoked cookie cannot be replayed. The current session returns 409: use ordinary logout instead. Unknown handles return 404. This is single-operator local control, not tenant roles or remote production authentication. A customer's session gets and ends only its own login's sessions (a handle it does not manage answers 404 session_not_found); an admin viewing as a customer gets 403 admin_only.", Security: writeSecurity, Parameters: []*huma.Param{{Name: "id", In: "path", Required: true, Schema: managementID}, origin(), csrf()}, RequestBody: emptyBody, Responses: responses("OperatorSessionRevocation", 400, 401, 403, 404, 409, 413, 415, 503)})
	tokenID := &huma.Schema{Type: "string", MinLength: &idLength, MaxLength: &idLength, Pattern: `^[0-9a-f]{32}$`, Description: "Public token handle for revocation. Not the token."}
	tokenScope := func() *huma.Schema {
		return &huma.Schema{Type: "string", Enum: []any{"admin", "websites", "websites_sign_in", "look"}, Default: "admin", Description: "websites: only the routes the WHMCS module calls (Websites only in the panel). websites_sign_in: those routes and the sign-in link for a website, which opens that website's customer login with the customer's full access (Websites and client sign-in). admin: an admin session's access on the token routes (Full admin access). look: GET /api/v1/look alone, for another Sifruno's Servers page (Look only). Left out when creating, it is admin, so older clients keep working."}
	}
	nameMin, nameMax, daysMin, daysMax, tokenMax, prefixLen, apiTokenLen := 1, 64, float64(1), float64(365), 32, 10, 47
	schemas["OperatorAPIToken"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"id", "name", "prefix", "created_at", "expires_at", "last_used_at", "expired", "scope"}, Properties: map[string]*huma.Schema{
		"id": tokenID, "name": {Type: "string", MinLength: &nameMin, MaxLength: &nameMax}, "prefix": {Type: "string", MinLength: &prefixLen, MaxLength: &prefixLen, Pattern: `^sfr_[A-Za-z0-9_-]{6}$`, Description: "The token's first 10 characters, to tell tokens apart. Not enough to use it."},
		"created_at": {Type: "string", Format: "date-time"}, "expires_at": {Type: "string", Format: "date-time"},
		"last_used_at": {Type: "string", Format: "date-time", Nullable: true, Description: "Null until first use; saved at most once a minute."}, "expired": {Type: "boolean"},
		"scope": tokenScope(),
	}}
	schemas["OperatorAPITokenList"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"items", "capacity"}, Properties: map[string]*huma.Schema{
		"items": {Type: "array", MaxItems: &tokenMax, Items: ref("OperatorAPIToken"), Description: "Newest first. Expired tokens stay listed until revoked."}, "capacity": {Type: "integer", Enum: []any{32}},
	}}
	schemas["OperatorAPITokenCreate"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"name"}, Properties: map[string]*huma.Schema{
		"name":            {Type: "string", MinLength: &nameMin, MaxLength: &nameMax, Description: "Where the token is used, such as WHMCS. Unique regardless of case; no control or formatting characters, no outer spaces."},
		"expires_in_days": {Type: "integer", Minimum: &daysMin, Maximum: &daysMax, Default: 90},
		"scope":           tokenScope(),
	}}
	created := &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"id", "name", "prefix", "created_at", "expires_at", "last_used_at", "expired", "scope", "token"}, Properties: map[string]*huma.Schema{}}
	for k, v := range schemas["OperatorAPIToken"].Properties {
		created.Properties[k] = v
	}
	created.Properties["token"] = &huma.Schema{Type: "string", MinLength: &apiTokenLen, MaxLength: &apiTokenLen, Pattern: `^sfr_[A-Za-z0-9_-]{43}$`, ReadOnly: true, Format: "password", Description: "The token itself, returned only in this response. The server keeps only a keyed hash. Never log it."}
	schemas["OperatorAPITokenCreated"] = created
	add(&huma.Operation{OperationID: "operator-api-tokens", Method: http.MethodGet, Path: "/api/v1/session/tokens", Summary: "List API tokens", Description: "Needs a session; an API token cannot list tokens (403 token_not_allowed). Never returns a token or its hash.", Security: readSecurity, Responses: responses("OperatorAPITokenList", 401, 403, 503)})
	add(&huma.Operation{OperationID: "operator-create-api-token", Method: http.MethodPost, Path: "/api/v1/session/tokens", Summary: "Create an API token", Description: "Needs a session with Origin and CSRF; an API token cannot create tokens. The token is in this response only. Expiry is required: 90 days unless expires_in_days (1 to 365) is sent. scope is admin unless websites is sent. 422 invalid_token_name, invalid_expiry or invalid_scope; 409 token_name_taken or token_limit (32).", Security: writeSecurity, Parameters: []*huma.Param{origin(), csrf()}, RequestBody: setupBody("OperatorAPITokenCreate"), Responses: responses("OperatorAPITokenCreated", 400, 401, 403, 409, 413, 415, 422, 503)})
	add(&huma.Operation{OperationID: "operator-revoke-api-token", Method: http.MethodPost, Path: "/api/v1/session/tokens/{id}/revoke", Summary: "Revoke an API token", Description: "Send exactly an empty JSON object. The token stops working at once and is removed from the list; the answer describes it. Unknown handles return 404.", Security: writeSecurity, Parameters: []*huma.Param{{Name: "id", In: "path", Required: true, Schema: tokenID}, origin(), csrf()}, RequestBody: emptyBody, Responses: responses("OperatorAPIToken", 400, 401, 403, 404, 413, 415, 503)})
	accountID := &huma.Schema{Type: "string", MinLength: &idLength, MaxLength: &idLength, Pattern: `^[a-f0-9]{32}$`, Description: "A hosting account (website) ID."}
	sitesMax, customersMax := 64, 500
	customerNameMax, customerEmailMax := 100, 254
	customerName := &huma.Schema{Type: "string", MaxLength: &customerNameMax, Description: "Who the login is for, as the admin keeps it: at most 100 characters on one line, trimmed. Empty when not set. The customer never sees it."}
	customerEmail := &huma.Schema{Type: "string", MaxLength: &customerEmailMax, Description: "A contact address the admin keeps: empty, or one local@domain of at most 254 characters with no spaces, trimmed. The panel sends nothing to it by itself, and the customer never sees it."}
	websites := &huma.Schema{Type: "array", MaxItems: &sitesMax, Items: accountID, Description: "The websites the customer may reach: 1 to 64 hosting account IDs on this server, kept sorted without repeats."}
	peopleMax := 10
	personUser := username()
	personUser.Description = "The customer's username, a dot, and at least 2 lowercase letters, digits, dashes or underscores: bakery.ali."
	personName := &huma.Schema{Type: "string", MaxLength: &customerNameMax, Description: "Who the person is: at most 100 characters on one line, trimmed. Empty when not set."}
	person := func(more map[string]*huma.Schema) *huma.Schema {
		out := &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"username", "name", "disabled", "setup", "setup_expires_at", "created_at"}, Properties: map[string]*huma.Schema{
			"username": personUser, "name": personName, "disabled": {Type: "boolean", Description: "An admin turned this login off."},
			"setup":            {Type: "string", Enum: []any{"done", "pending", "expired"}, Description: "done once the person can sign in; pending while the setup link works; expired after 24 hours."},
			"setup_expires_at": {Type: "string", Format: "date-time", Nullable: true}, "created_at": {Type: "string", Format: "date-time"},
		}}
		for name, schema := range more {
			out.Required, out.Properties[name] = append(out.Required, name), schema
		}
		return out
	}
	schemas["OperatorPerson"] = person(nil)
	schemas["OperatorPersonSetupLink"] = person(map[string]*huma.Schema{"setup_link": {Type: "string", ReadOnly: true, Format: "password", Description: "The one-time setup link to send the person, valid for 24 hours. Returned only here; the server keeps its SHA-256. Never log it."}})
	schemas["OperatorPeople"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"items", "capacity"}, Properties: map[string]*huma.Schema{
		"items": {Type: "array", MaxItems: &peopleMax, Items: ref("OperatorPerson"), Description: "By username."}, "capacity": {Type: "integer", Enum: []any{10}},
	}}
	schemas["OperatorPersonCreate"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"username"}, Properties: map[string]*huma.Schema{"username": personUser, "name": personName}}
	resellerMin, resellerNone, resellerMax, resellerSites, resellerPlans := float64(1), float64(0), float64(100), float64(64), 50
	planIDs := func(description string) *huma.Schema {
		return &huma.Schema{Type: "array", MaxItems: &resellerPlans, UniqueItems: true, Items: &huma.Schema{Type: "string", Pattern: "^[a-f0-9]{32}$"}, Description: description}
	}
	resellerSchema := &huma.Schema{Type: "object", Nullable: true, AdditionalProperties: false, Required: []string{"customers"}, Properties: map[string]*huma.Schema{
		"customers": {Type: "integer", Minimum: &resellerMin, Maximum: &resellerMax, Description: "How many customers it may have."},
		"websites":  {Type: "integer", Minimum: &resellerMin, Maximum: &resellerSites, Description: "How many websites it may have in all, given or made, before it can make no more. Left out: it makes none."},
		"plans":     planIDs("The IDs of the plans it may put a website it makes on. One that was deleted since counts for nothing. Left out with websites."),
	}, Description: "Null, or for a reseller how many customers of its own it may have, and which websites it may make."}
	schemas["OperatorResellerGrant"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"customers"}, Properties: map[string]*huma.Schema{
		"customers": {Type: "integer", Minimum: &resellerNone, Maximum: &resellerMax, Description: "How many customers the reseller may have; 0 makes the login no reseller."},
		"websites":  {Type: "integer", Minimum: &resellerNone, Maximum: &resellerSites, Description: "How many websites it may have in all, given or made, before it can make no more. 0 or left out: it makes none. A number below what it has stops new ones only."},
		"plans":     planIDs("The IDs of the plans it may put a website it makes on: at least one when websites is above 0, and none otherwise."),
	}}
	schemas["OperatorCustomerLogin"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"username", "name", "email", "websites", "disabled", "setup", "setup_expires_at", "created_at", "people", "of", "reseller", "under"}, Properties: map[string]*huma.Schema{
		"people":   {Type: "array", MaxItems: &peopleMax, Items: ref("OperatorPerson"), Description: "Who else signs in for this customer, by username."},
		"of":       {Type: "string", Description: "Empty for a customer's own login. For a person a customer added, that customer's username: the person reaches its websites and has none of its own."},
		"reseller": resellerSchema,
		"under":    {Type: "string", Description: "Empty, or for a customer of a reseller that reseller's username. Its websites are always some of the reseller's."},
		"username": username(), "name": customerName, "email": customerEmail, "websites": websites, "disabled": {Type: "boolean", Description: "A turned-off login cannot sign in or set up; its sessions ended when it was turned off."},
		"setup":            {Type: "string", Enum: []any{"done", "pending", "expired"}, Description: "done once the customer chose a password and connected an authenticator app; pending while its setup link works; expired after 24 hours."},
		"setup_expires_at": {Type: "string", Format: "date-time", Nullable: true}, "created_at": {Type: "string", Format: "date-time"},
	}}
	schemas["OperatorCustomerLoginList"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"items", "capacity"}, Properties: map[string]*huma.Schema{
		"items": {Type: "array", MaxItems: &customersMax, Items: ref("OperatorCustomerLogin"), Description: "By username."}, "capacity": {Type: "integer", Enum: []any{500}},
	}}
	schemas["OperatorMyCustomers"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"items", "capacity"}, Properties: map[string]*huma.Schema{
		"items":    {Type: "array", Items: ref("OperatorCustomerLogin"), Description: "By username: the reseller's own customers, and nobody else's."},
		"capacity": {Type: "integer", Minimum: &resellerMin, Maximum: &resellerMax, Description: "How many customers the reseller may have."},
	}}
	linkSchema := &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"username", "name", "email", "websites", "disabled", "setup", "setup_expires_at", "created_at", "people", "of", "reseller", "under", "setup_link"}, Properties: map[string]*huma.Schema{}}
	for k, v := range schemas["OperatorCustomerLogin"].Properties {
		linkSchema.Properties[k] = v
	}
	linkSchema.Properties["setup_link"] = &huma.Schema{Type: "string", ReadOnly: true, Format: "password", Description: "The one-time setup link to send the customer, valid for 24 hours: the panel's address (when the HTTPS listener is set) and /setup#<secret>, else the path only. Returned only here; the server keeps its SHA-256. Never log it."}
	schemas["OperatorCustomerSetupLink"] = linkSchema
	schemas["OperatorCustomerCreate"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"username", "websites"}, Properties: map[string]*huma.Schema{"username": username(), "name": customerName, "email": customerEmail, "websites": websites}}
	schemas["OperatorCustomerProfile"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"name", "email"}, Properties: map[string]*huma.Schema{"name": customerName, "email": customerEmail}}
	schemas["OperatorCustomerWebsites"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"websites"}, Properties: map[string]*huma.Schema{"websites": websites}}
	schemas["OperatorCustomerState"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"disabled"}, Properties: map[string]*huma.Schema{"disabled": {Type: "boolean"}}}
	linkSecret := token()
	linkSecret.WriteOnly, linkSecret.Format, linkSecret.Description = true, "password", "The secret after # in the setup link."
	schemas["OperatorCustomerSetupBegin"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"token"}, Properties: map[string]*huma.Schema{"token": linkSecret}}
	schemas["OperatorSignInLinkFinish"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"token"}, Properties: map[string]*huma.Schema{"token": linkSecret}}
	schemas["OperatorCustomerSetupFinish"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"token", "password", "totp_code"}, Properties: map[string]*huma.Schema{"token": linkSecret, "password": password, "totp_code": code}}
	customerSecret := &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"username", "secret", "otpauth_uri", "expires_at"}, Properties: map[string]*huma.Schema{"username": username()}}
	for k, v := range schemas["OperatorSetupSecret"].Properties {
		customerSecret.Properties[k] = v
	}
	schemas["OperatorCustomerSetupSecret"] = customerSecret
	schemas["OperatorViewAs"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"username"}, Properties: map[string]*huma.Schema{"username": username()}}
	customerPath := &huma.Param{Name: "username", In: "path", Required: true, Schema: username()}
	adminOnly := " Needs an admin's own session with Origin and CSRF: not an API token (403 token_not_allowed), not a customer, and not an admin viewing as a customer (403 admin_only)."
	add(&huma.Operation{OperationID: "operator-customers", Method: http.MethodGet, Path: "/api/v1/session/customers", Summary: "List customer logins", Description: "Needs an admin's own session. Never returns a password hash, authenticator secret or setup link.", Security: readSecurity, Responses: responses("OperatorCustomerLoginList", 401, 403, 503)})
	add(&huma.Operation{OperationID: "operator-create-customer", Method: http.MethodPost, Path: "/api/v1/session/customers", Summary: "Give a customer a login for its websites", Description: "Creates the login and its one-time setup link, which the customer opens to choose a password and connect an authenticator app. The websites must be on this server (422 unknown_website; 503 when the Panel helper does not answer). A username an admin or customer has is refused (409 username_taken); at most 500 logins (409 customer_limit). A name and contact email are optional (422 invalid_name or invalid_email). Bounded to 4096 bytes." + adminOnly, Security: writeSecurity, Parameters: []*huma.Param{origin(), csrf()}, RequestBody: setupBody("OperatorCustomerCreate"), Responses: responses("OperatorCustomerSetupLink", 400, 401, 403, 409, 413, 415, 422, 503)})
	add(&huma.Operation{OperationID: "operator-customer-websites", Method: http.MethodPost, Path: "/api/v1/session/customers/{username}/websites", Summary: "Change the websites a customer may reach", Description: "Replaces the list; it applies to the customer's next request. A deleted website leaves every list by itself. A website that is not on this server is refused (422 unknown_website), unless the login already had it, as one brought back from a lost server does: then it is left out. A reseller keeps a website one of its customers has (409 website_with_customer, naming the customer), and a reseller's customer gets only what its reseller has (409 not_resellers_website)." + adminOnly, Security: writeSecurity, Parameters: []*huma.Param{customerPath, origin(), csrf()}, RequestBody: setupBody("OperatorCustomerWebsites"), Responses: responses("OperatorCustomerLogin", 400, 401, 403, 404, 409, 413, 415, 422, 503)})
	add(&huma.Operation{OperationID: "operator-customer-profile", Method: http.MethodPost, Path: "/api/v1/session/customers/{username}/profile", Summary: "Change the name and contact email kept for a customer login", Description: "Replaces both; an empty one clears it (422 invalid_name or invalid_email). They are the admin's records: the customer's session never receives them, and the panel sends nothing to the address by itself. The name of a person a customer added is also on that customer's own list, which may set it when adding them. Bounded to 4096 bytes." + adminOnly, Security: writeSecurity, Parameters: []*huma.Param{customerPath, origin(), csrf()}, RequestBody: setupBody("OperatorCustomerProfile"), Responses: responses("OperatorCustomerLogin", 400, 401, 403, 404, 413, 415, 422, 503)})
	add(&huma.Operation{OperationID: "operator-customer-state", Method: http.MethodPost, Path: "/api/v1/session/customers/{username}/state", Summary: "Turn a customer login off or on", Description: "Turning it off ends the customer's sessions at once and stops its setup link; its sign-in then gets the same 401 as a wrong password. The people the customer added stop with it, and are back when it is turned on. A reseller's customers do not stop with it." + adminOnly, Security: writeSecurity, Parameters: []*huma.Param{customerPath, origin(), csrf()}, RequestBody: setupBody("OperatorCustomerState"), Responses: responses("OperatorCustomerLogin", 400, 401, 403, 404, 413, 415, 422, 503)})
	add(&huma.Operation{OperationID: "operator-customer-setup-link", Method: http.MethodPost, Path: "/api/v1/session/customers/{username}/setup-link", Summary: "Reset a customer login with a new setup link", Description: "Clears the password and authenticator, ends the customer's sessions, and replaces any earlier link. The people the customer added keep their logins. Send exactly an empty JSON object." + adminOnly, Security: writeSecurity, Parameters: []*huma.Param{customerPath, origin(), csrf()}, RequestBody: emptyBody, Responses: responses("OperatorCustomerSetupLink", 400, 401, 403, 404, 413, 415, 503)})
	add(&huma.Operation{OperationID: "operator-delete-customer", Method: http.MethodPost, Path: "/api/v1/session/customers/{username}/delete", Summary: "Remove a customer login", Description: "Ends the customer's sessions and takes admins viewing as it back to their own view. The people the customer added are removed with it. The websites stay. A reseller is refused while it has customers (409 reseller_has_customers). Send exactly an empty JSON object." + adminOnly, Security: writeSecurity, Parameters: []*huma.Param{customerPath, origin(), csrf()}, RequestBody: emptyBody, Responses: responses("OperatorCustomerLogin", 400, 401, 403, 404, 409, 413, 415, 503)})
	add(&huma.Operation{OperationID: "operator-customer-reseller", Method: http.MethodPost, Path: "/api/v1/session/customers/{username}/reseller", Summary: "Let a customer have customers of its own", Description: "Makes the login a reseller, changes how many customers it may have and which websites it may make, or with 0 customers ends it. The body is the whole grant: what it leaves out, the reseller no longer has. A reseller gives logins to its own customers under /api/v1/session/my-customers, each for some of its own websites. 409 customers_person for a person a customer added, resellers_customer for a customer of a reseller, and reseller_has_customers for fewer than it has. 422 invalid_request outside 0 to 100, invalid_websites outside 0 to 64, and invalid_plans for websites without a plan, plans without websites, or a plan that is not on this server." + adminOnly, Security: writeSecurity, Parameters: []*huma.Param{customerPath, origin(), csrf()}, RequestBody: setupBody("OperatorResellerGrant"), Responses: responses("OperatorCustomerLogin", 400, 401, 403, 404, 409, 413, 415, 422, 503)})
	add(&huma.Operation{OperationID: "operator-customer-add-person", Method: http.MethodPost, Path: "/api/v1/session/customers/{username}/people", Summary: "Add a person to a customer", Description: "The person signs in with a username, password and code of their own, and reaches the customer's websites. The answer has the one-time setup link. The other routes for a customer login work on a person's username too, except the websites (409 customers_person). 422 invalid_username when it does not start with the customer's and a dot; 409 username_taken, people_limit (10) or customer_limit." + adminOnly, Security: writeSecurity, Parameters: []*huma.Param{customerPath, origin(), csrf()}, RequestBody: setupBody("OperatorPersonCreate"), Responses: responses("OperatorPersonSetupLink", 400, 401, 403, 404, 409, 413, 415, 422, 503)})
	own := " Needs the session of a reseller's own login: not a customer that is no reseller (403 reseller_only), not a person the reseller added (403 main_login_only), not an admin (403 customer_only), and not an API token (403 token_not_allowed)."
	ownChange := own + " With Origin and CSRF; an admin viewing as the reseller is refused (403 admin_only). A username that is not one of the reseller's customers gets 404 customer_not_found, whoever it is, and a website that is not on its own list 422 unknown_website. 409 login_changed when the reseller's login was turned off or the grant ended meanwhile."
	add(&huma.Operation{OperationID: "operator-my-customers", Method: http.MethodGet, Path: "/api/v1/session/my-customers", Summary: "List a reseller's customers", Description: "What an admin's list says of them. Never returns a password hash, authenticator secret or setup link. An admin viewing as the reseller reads it too." + own, Security: readSecurity, Responses: responses("OperatorMyCustomers", 401, 403, 503)})
	add(&huma.Operation{OperationID: "operator-my-customer-create", Method: http.MethodPost, Path: "/api/v1/session/my-customers", Summary: "Add a customer to a reseller", Description: "Creates a login for some of the reseller's own websites, with its one-time setup link, which is in this answer only. 409 username_taken, reseller_limit at the number an admin chose, customer_limit when the server has 500 logins; 422 invalid_username, also for one with a dot or one that starts with whmcs-, invalid_name, invalid_email or invalid_websites. Bounded to 4096 bytes." + ownChange, Security: writeSecurity, Parameters: []*huma.Param{origin(), csrf()}, RequestBody: setupBody("OperatorCustomerCreate"), Responses: responses("OperatorCustomerSetupLink", 400, 401, 403, 409, 413, 415, 422, 503)})
	for _, op := range []struct {
		action, summary, description string
		body                         *huma.RequestBody
		result                       string
	}{
		{"websites", "Change the websites of a reseller's customer", "Replaces the list, from the reseller's own websites; it applies to the customer's next request.", setupBody("OperatorCustomerWebsites"), "OperatorCustomerLogin"},
		{"profile", "Change the name and contact email of a reseller's customer", "Replaces both; an empty one clears it. The customer's own session never receives them.", setupBody("OperatorCustomerProfile"), "OperatorCustomerLogin"},
		{"state", "Turn a reseller's customer off or on", "Turning it off ends the customer's sessions, and its people's, at once.", setupBody("OperatorCustomerState"), "OperatorCustomerLogin"},
		{"setup-link", "Reset a reseller's customer with a new setup link", "Clears the password and authenticator, ends the customer's sessions, and replaces any earlier link. Send exactly an empty JSON object.", emptyBody, "OperatorCustomerSetupLink"},
		{"delete", "Remove a reseller's customer", "Ends the customer's sessions and removes the people it added with it. The websites stay with the reseller. Send exactly an empty JSON object.", emptyBody, "OperatorCustomerLogin"},
	} {
		add(&huma.Operation{OperationID: "operator-my-customer-" + op.action, Method: http.MethodPost, Path: "/api/v1/session/my-customers/{username}/" + op.action, Summary: op.summary, Description: op.description + ownChange, Security: writeSecurity, Parameters: []*huma.Param{customerPath, origin(), csrf()}, RequestBody: op.body, Responses: responses(op.result, 400, 401, 403, 404, 409, 413, 415, 422, 503)})
	}
	linkNote := " No session needed; on loopback and the HTTPS listener, with the exact Origin. A wrong, used, expired or turned-off link gets 404 setup_link_invalid; wrong links are limited like wrong API tokens (429 with Retry-After), and a valid link always works."
	add(&huma.Operation{OperationID: "operator-customer-setup-begin", Method: http.MethodPost, Path: "/api/v1/session/customer-setup/begin", Summary: "Start a setup from its link: issue an authenticator secret", Description: "The secret is kept for this link for 10 minutes; opening the link again replaces it." + linkNote, Security: []map[string][]string{}, Parameters: []*huma.Param{origin()}, RequestBody: setupBody("OperatorCustomerSetupBegin"), Responses: responses("OperatorCustomerSetupSecret", 400, 403, 404, 413, 415, 429, 503)})
	add(&huma.Operation{OperationID: "operator-customer-setup-finish", Method: http.MethodPost, Path: "/api/v1/session/customer-setup/finish", Summary: "Finish a setup from its link and sign in", Description: "Needs the link, a valid password and the current code from the app (422 invalid_password or invalid_code; 409 setup_expired after 10 minutes). The link then stops working, and the response starts a session for its login: a customer's, or an admin's who was added or whose sign-in was reset." + linkNote, Security: []map[string][]string{}, Parameters: []*huma.Param{origin()}, RequestBody: setupBody("OperatorCustomerSetupFinish"), Responses: responses("OperatorSession", 400, 403, 404, 409, 413, 415, 422, 429, 503)})
	resetSecret := *linkSecret
	resetSecret.Description = "What follows # in the emailed link."
	schemas["OperatorPasswordResetStatus"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"available"}, Properties: map[string]*huma.Schema{
		"available": {Type: "boolean", Description: "True when an admin turned the links on, an email account is saved, and the panel has an address of its own."},
	}}
	schemas["OperatorPasswordResetRequest"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"username"}, Properties: map[string]*huma.Schema{"username": {Type: "string", Description: "The login's username. Any text gets the same answer."}}}
	schemas["OperatorPasswordResetAccepted"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"accepted"}, Properties: map[string]*huma.Schema{"accepted": {Type: "boolean", Enum: []any{true}}}}
	schemas["OperatorPasswordResetOpen"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"token"}, Properties: map[string]*huma.Schema{"token": &resetSecret}}
	schemas["OperatorPasswordResetLink"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"username", "expires_at"}, Properties: map[string]*huma.Schema{"username": username(), "expires_at": {Type: "string", Format: "date-time"}}}
	resetPassword := &huma.Schema{Type: "string", MinLength: &passwordMin, MaxLength: &passwordMax, WriteOnly: true, Format: "password", Description: "The new password: at least 12 characters, at most 256 bytes, not the username. Stored only as an Argon2id hash."}
	schemas["OperatorPasswordResetFinish"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"token", "password", "totp_code"}, Properties: map[string]*huma.Schema{"token": &resetSecret, "password": resetPassword, "totp_code": code}}
	resetNote := " No session needed; on loopback and the HTTPS listener, with the exact Origin. A wrong, used or expired link, or one whose login has another password by now, gets 404 reset_link_invalid; requests and wrong links share a limit (429 with Retry-After), and a valid link is never refused for it."
	add(&huma.Operation{OperationID: "operator-password-reset-status", Method: http.MethodGet, Path: "/api/v1/session/password-reset", Summary: "Whether the sign-in page offers a link for a forgotten password", Description: "No session needed. Says nothing about any login.", Security: []map[string][]string{}, Responses: responses("OperatorPasswordResetStatus", 403)})
	add(&huma.Operation{OperationID: "operator-password-reset-request", Method: http.MethodPost, Path: "/api/v1/session/password-reset/request", Summary: "Ask for a link to choose a new password", Description: "Answers the same for every username, before any is looked up. A customer's own login that is set up, turned on and has an email address is then sent a link that works once, for an hour: at most 3 at once and one more every hour. Admins, the people a customer added and a reseller's customers are sent none. 409 password_reset_off while an admin has not turned it on." + resetNote, Security: []map[string][]string{}, Parameters: []*huma.Param{origin()}, RequestBody: setupBody("OperatorPasswordResetRequest"), Responses: responses("OperatorPasswordResetAccepted", 400, 403, 409, 413, 415, 429)})
	add(&huma.Operation{OperationID: "operator-password-reset-open", Method: http.MethodPost, Path: "/api/v1/session/password-reset/open", Summary: "Say whose login an emailed link is for", Description: "Opening a link does not use it up." + resetNote, Security: []map[string][]string{}, Parameters: []*huma.Param{origin()}, RequestBody: setupBody("OperatorPasswordResetOpen"), Responses: responses("OperatorPasswordResetLink", 400, 403, 404, 409, 413, 415, 429)})
	add(&huma.Operation{OperationID: "operator-password-reset-finish", Method: http.MethodPost, Path: "/api/v1/session/password-reset/finish", Summary: "Choose a new password from an emailed link and sign in", Description: "Needs the link, a valid password (422 invalid_password) and the current code from the authenticator app the login already has (422 invalid_code; after 5 wrong codes the link stops working). Each try takes one from the username's sign-in limit. 409 password_changed means that the password is saved and only the sign-in failed. The login's other sessions end, its authenticator app and passkeys stay, and the response starts a session." + resetNote, Security: []map[string][]string{}, Parameters: []*huma.Param{origin()}, RequestBody: setupBody("OperatorPasswordResetFinish"), Responses: responses("OperatorSession", 400, 403, 404, 409, 413, 415, 422, 429, 503)})
	schemas["OperatorAdminReset"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"username", "setup_link", "expires_at"}, Properties: map[string]*huma.Schema{
		"username":   username(),
		"setup_link": {Type: "string", ReadOnly: true, Format: "password", Description: "The one-time setup link, valid for 24 hours: the panel's address (when the HTTPS listener is set) and /setup#<secret>, else the path only. Returned only here; the server keeps its SHA-256. Never log it."},
		"expires_at": {Type: "string", Format: "date-time"},
	}}
	add(&huma.Operation{OperationID: "operator-reset-admin-sign-in", Method: http.MethodPost, Path: "/api/v1/session/admins/{username}/reset", Summary: "Reset an admin's sign-in with a setup link", Description: "For an admin who lost the password or authenticator app (panelctl admin reset). Ends that admin's password, authenticator, passkeys and sessions, and answers a one-time setup link. The setup links of other admins who are still waiting stop working in the same change: they show as expired and need a new link. Only the access key's session, and only on the server itself: never the HTTPS listener (403 local_access_required), a session signed in with a username (403 access_key_required) or an API token. 409 no_admin before first-run setup; 404 admin_not_found for a username no admin has. Send exactly an empty JSON object, with Origin and CSRF.", Security: writeSecurity, Parameters: []*huma.Param{customerPath, origin(), csrf()}, RequestBody: emptyBody, Responses: responses("OperatorAdminReset", 400, 401, 403, 404, 409, 413, 415, 503)})
	add(&huma.Operation{OperationID: "operator-sign-in-link-finish", Method: http.MethodPost, Path: "/api/v1/session/sign-in-link/finish", Summary: "Sign a customer in from a one-time sign-in link", Description: "The link comes from POST /api/v1/websites/sites/{account_id}/sign-in-link, works once and for 60 seconds, and starts a customer session (not kept signed in) for the login it was made for. It is refused when that login has since been turned off, reset or removed, or no longer has the website. No session needed; on loopback and the HTTPS listener, with the exact Origin. A wrong, used or expired link gets 404 sign_in_link_invalid; wrong links are limited like wrong setup links (429 with Retry-After), and a valid link always works.", Security: []map[string][]string{}, Parameters: []*huma.Param{origin()}, RequestBody: setupBody("OperatorSignInLinkFinish"), Responses: responses("OperatorSession", 400, 403, 404, 413, 415, 429, 503)})
	add(&huma.Operation{OperationID: "operator-view-as", Method: http.MethodPost, Path: "/api/v1/session/view-as", Summary: "View the panel as a customer", Description: "The current admin session takes the customer's access, and only that, until it goes back; the broker records its changes as admin:<name> as customer:<customer>. Unknown customers get 404 customer_not_found." + adminOnly, Security: writeSecurity, Parameters: []*huma.Param{origin(), csrf()}, RequestBody: setupBody("OperatorViewAs"), Responses: responses("OperatorSession", 400, 401, 403, 404, 413, 415, 503)})
	add(&huma.Operation{OperationID: "operator-view-as-end", Method: http.MethodPost, Path: "/api/v1/session/view-as/end", Summary: "Go back to the admin's own view", Description: "Works while viewing as a customer, also one removed meanwhile. A customer's own session gets 403 admin_only.", Security: writeSecurity, Parameters: []*huma.Param{origin(), csrf()}, RequestBody: &huma.RequestBody{Required: false, Content: map[string]*huma.MediaType{"application/json": {Schema: ref("OperatorLogout")}}}, Responses: responses("OperatorSession", 400, 401, 403, 413, 415, 503)})
	currentPassword := &huma.Schema{Type: "string", MaxLength: &passwordMax, WriteOnly: true, Format: "password", Description: "The password the person signs in with now."}
	chosenPassword := &huma.Schema{Type: "string", MinLength: &passwordMin, MaxLength: &passwordMax, WriteOnly: true, Format: "password", Description: "The new password: at least 12 characters, at most 256 bytes, not the username and not the current one. Stored only as an Argon2id hash."}
	schemas["OperatorPasswordChange"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"current_password", "totp_code", "new_password"}, Properties: map[string]*huma.Schema{"current_password": currentPassword, "totp_code": code, "new_password": chosenPassword}}
	schemas["OperatorPasswordChanged"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"other_sessions_ended"}, Properties: map[string]*huma.Schema{"other_sessions_ended": {Type: "integer", Minimum: &countMin, Maximum: &countMax, Description: "How many other sessions of this login were signed out."}}}
	schemas["OperatorAuthenticatorBegin"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"current_password", "totp_code"}, Properties: map[string]*huma.Schema{"current_password": currentPassword, "totp_code": code}}
	newCode := *code
	newCode.Description = "A current code from the new authenticator entry."
	schemas["OperatorAuthenticatorFinish"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"totp_code"}, Properties: map[string]*huma.Schema{"totp_code": &newCode}}
	schemas["OperatorAuthenticatorChanged"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"changed"}, Properties: map[string]*huma.Schema{"changed": {Type: "boolean", Enum: []any{true}}}}
	ownLogin := " Needs the person's own session with Origin and CSRF, signed in with a username (an admin's or a customer's): not an API token (403 token_not_allowed), not the access key (403 admin_sign_in_required), and not an admin viewing as a customer (403 viewing_as_customer). Each try takes one from the username's sign-in limit, as a sign-in does (429 with Retry-After); a wrong current password or code gets one answer, 422 invalid_credentials, and a code works once."
	add(&huma.Operation{OperationID: "operator-change-password", Method: http.MethodPost, Path: "/api/v1/session/password", Summary: "Change your own password", Description: "Needs the current password and a current code. The new password follows the sign-up rules (422 invalid_password) and is stored as an Argon2id hash. The person's other sessions end; this one stays." + ownLogin, Security: writeSecurity, Parameters: []*huma.Param{origin(), csrf()}, RequestBody: setupBody("OperatorPasswordChange"), Responses: responses("OperatorPasswordChanged", 400, 401, 403, 409, 413, 415, 422, 429, 503)})
	add(&huma.Operation{OperationID: "operator-authenticator-begin", Method: http.MethodPost, Path: "/api/v1/session/authenticator/begin", Summary: "Start moving your codes to a new authenticator app", Description: "Needs the current password and a current code from the app in use. Issues a new key to this session for 10 minutes; the old app keeps working until the change is finished." + ownLogin, Security: writeSecurity, Parameters: []*huma.Param{origin(), csrf()}, RequestBody: setupBody("OperatorAuthenticatorBegin"), Responses: responses("OperatorSetupSecret", 400, 401, 403, 409, 413, 415, 422, 429, 503)})
	add(&huma.Operation{OperationID: "operator-authenticator-finish", Method: http.MethodPost, Path: "/api/v1/session/authenticator/finish", Summary: "Finish moving your codes to the new authenticator app", Description: "Needs the session that started it and a code from the new app (422 invalid_code; 409 authenticator_change_expired after 10 minutes). The new key then replaces the old one; other sessions stay. Needs the person's own session with Origin and CSRF, signed in with a username, as for the start.", Security: writeSecurity, Parameters: []*huma.Param{origin(), csrf()}, RequestBody: setupBody("OperatorAuthenticatorFinish"), Responses: responses("OperatorAuthenticatorChanged", 400, 401, 403, 409, 413, 415, 422, 503)})
	passkeyID := &huma.Schema{Type: "string", MinLength: &idLength, MaxLength: &idLength, Pattern: `^[0-9a-f]{32}$`, Description: "Public passkey handle for removal. Not the credential ID."}
	base64url := func(description string) *huma.Schema {
		return &huma.Schema{Type: "string", Pattern: `^[A-Za-z0-9_-]+$`, Description: description}
	}
	passkeyMax, passkeyName, passkeyNameMax := 10, 1, 64
	schemas["OperatorPasskeyStatus"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"available"}, Properties: map[string]*huma.Schema{
		"available": {Type: "boolean", Description: "True when the panel was opened at one of its --panel-host names over its HTTPS listener and browsers trust its certificate for that name. Passkeys never work at an IP address (it cannot be a relying party ID) or on the server's loopback address."},
		"detail":    {Type: "string", Description: "When not available: why, and what to do next, in plain words for the person."},
		"address":   {Type: "string", Format: "uri", Description: "The panel's https address at its name, where passkeys work, when it has one."},
	}}
	schemas["OperatorPasskey"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"id", "credential_id", "name", "created_at", "synced", "blocked"}, Properties: map[string]*huma.Schema{
		"id": passkeyID, "credential_id": base64url("The credential ID, base64url without padding, as the browser's passkey manager knows it."),
		"name":       {Type: "string", MinLength: &passkeyName, MaxLength: &passkeyNameMax, Description: "The name the person gave it, such as the device or password manager it is saved in."},
		"created_at": {Type: "string", Format: "date-time"}, "last_used_at": {Type: "string", Format: "date-time", Description: "Present once it signed in."},
		"synced":  {Type: "boolean", Description: "The passkey is backed up, as passkeys in a password manager or a phone's account are."},
		"blocked": {Type: "boolean", Description: "The passkey reported fewer uses than before, which can mean it was copied, so it signs in no more. Remove it and add it again."},
	}}
	schemas["OperatorPasskeyList"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"items", "capacity", "available"}, Properties: map[string]*huma.Schema{
		"items":    {Type: "array", MaxItems: &passkeyMax, Items: ref("OperatorPasskey"), Description: "The signed-in person's own passkeys, oldest first."},
		"capacity": {Type: "integer", Enum: []any{10}}, "available": {Type: "boolean"}, "detail": {Type: "string"}, "address": {Type: "string", Format: "uri"},
		"rp_id":   {Type: "string", Description: "When available: the relying party ID, for the browser's passkey manager (signalAllAcceptedCredentials)."},
		"user_id": base64url("When available and the login has passkeys: its WebAuthn user handle, 32 random bytes, for the browser's passkey manager."),
	}}
	webauthnOptions := func(description string) *huma.Schema {
		return &huma.Schema{Type: "object", Description: description + " Read with PublicKeyCredential.parse*OptionsFromJSON(); binary members are base64url."}
	}
	webauthnAnswer := func(description string) *huma.Schema {
		return &huma.Schema{Type: "object", WriteOnly: true, Description: description + " The browser's PublicKeyCredential.toJSON(); go-webauthn checks it."}
	}
	schemas["OperatorPasskeyCreation"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"options", "expires_at"}, Properties: map[string]*huma.Schema{
		"options":    webauthnOptions("PublicKeyCredentialCreationOptions: rp.id is the panel's name, user.id the login's handle, residentKey and userVerification required, no attestation, and excludeCredentials the login's passkeys."),
		"expires_at": {Type: "string", Format: "date-time", Description: "The step works once, for this session, until then (5 minutes)."},
	}}
	schemas["OperatorPasskeyAdd"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"name", "credential"}, Properties: map[string]*huma.Schema{
		"name":       {Type: "string", MinLength: &passkeyName, MaxLength: &passkeyNameMax, Description: "1 to 64 characters, no control characters; spaces around it are dropped."},
		"credential": webauthnAnswer("The new passkey from navigator.credentials.create()."),
	}}
	schemas["OperatorPasskeyCeremony"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"ceremony", "options", "expires_at"}, Properties: map[string]*huma.Schema{
		"ceremony":   token(),
		"options":    webauthnOptions("PublicKeyCredentialRequestOptions for any passkey of this panel: rpId the panel's name, userVerification required, no allowCredentials."),
		"expires_at": {Type: "string", Format: "date-time", Description: "The ceremony works once until then (5 minutes)."},
	}}
	schemas["OperatorPasskeyLogin"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"ceremony", "credential"}, Properties: map[string]*huma.Schema{
		"ceremony":   token(),
		"credential": webauthnAnswer("The answer from navigator.credentials.get()."),
		"remember":   {Type: "boolean", Description: "Keep me signed in on this device, as for a password sign-in."},
	}}
	passkeyNote := " Passkeys work only at the panel's name over the HTTPS listener with a certificate browsers trust; anywhere else this answers 409 passkeys_unavailable with what to do next."
	passkeyPath := &huma.Param{Name: "id", In: "path", Required: true, Schema: passkeyID}
	add(&huma.Operation{OperationID: "operator-passkeys", Method: http.MethodGet, Path: "/api/v1/session/passkeys", Summary: "List your own passkeys", Description: "Also says whether passkeys work where the panel is open. Needs the person's own session, signed in with a username: not an API token, not the access key (403 admin_sign_in_required), not an admin viewing as a customer (403 viewing_as_customer).", Security: readSecurity, Responses: responses("OperatorPasskeyList", 401, 403, 409, 503)})
	add(&huma.Operation{OperationID: "operator-passkey-begin", Method: http.MethodPost, Path: "/api/v1/session/passkeys/begin", Summary: "Start adding a passkey to your login", Description: "Needs the current password and a current code, counted like a password change (422 invalid_credentials, 429 rate_limited); the code works once. At most 10 passkeys (409 passkey_limit)." + passkeyNote + ownLogin, Security: writeSecurity, Parameters: []*huma.Param{origin(), csrf()}, RequestBody: setupBody("OperatorAuthenticatorBegin"), Responses: responses("OperatorPasskeyCreation", 400, 401, 403, 409, 413, 415, 422, 429, 503)})
	add(&huma.Operation{OperationID: "operator-passkey-finish", Method: http.MethodPost, Path: "/api/v1/session/passkeys/finish", Summary: "Finish adding a passkey", Description: "Needs the session that began it, within 5 minutes, once (409 passkey_expired). The passkey must verify the user (422 passkey_not_added); one already on any login is refused (409 passkey_exists). Kept with the login in admins.json or customers.json. Bounded to 16 KiB." + passkeyNote + ownLogin, Security: writeSecurity, Parameters: []*huma.Param{origin(), csrf()}, RequestBody: setupBody("OperatorPasskeyAdd"), Responses: responses("OperatorPasskey", 400, 401, 403, 409, 413, 415, 422, 503)})
	add(&huma.Operation{OperationID: "operator-passkey-remove", Method: http.MethodPost, Path: "/api/v1/session/passkeys/{id}/remove", Summary: "Remove one of your passkeys", Description: "Send exactly an empty JSON object. Answers the passkeys left (404 passkey_not_found for one already gone)." + ownLogin, Security: writeSecurity, Parameters: []*huma.Param{passkeyPath, origin(), csrf()}, RequestBody: emptyBody, Responses: responses("OperatorPasskeyList", 400, 401, 403, 404, 409, 413, 415, 503)})
	add(&huma.Operation{OperationID: "operator-passkey-login-status", Method: http.MethodGet, Path: "/api/v1/session/passkey-login", Summary: "Whether the sign-in page offers passkeys here", Description: "No session needed. Reveals only how the panel is reached.", Security: []map[string][]string{}, Responses: responses("OperatorPasskeyStatus", 403)})
	add(&huma.Operation{OperationID: "operator-passkey-login-begin", Method: http.MethodPost, Path: "/api/v1/session/passkey-login/begin", Summary: "Start signing in with a passkey", Description: "No session needed; the exact Origin. Answers a challenge for any passkey of this panel and a ceremony token that binds it to this request. At most 256 ceremonies wait at once; the oldest makes room." + passkeyNote, Security: []map[string][]string{}, Parameters: []*huma.Param{origin()}, RequestBody: emptyBody, Responses: responses("OperatorPasskeyCeremony", 400, 403, 409, 413, 415, 503)})
	add(&huma.Operation{OperationID: "operator-passkey-login-finish", Method: http.MethodPost, Path: "/api/v1/session/passkey-login/finish", Summary: "Sign in with a passkey", Description: "No session needed; the exact Origin. The passkey's user handle names the login: an admin, or a customer whose login is set up and turned on, and the session is that login's, as after a password sign-in. Every try counts against the sign-in limits (429 rate_limited). A used or expired ceremony gets 409 passkey_expired; a passkey on no login 404 passkey_unknown (so the browser can drop it); a wrong answer 401 invalid_credentials; a passkey whose use count went back 401 passkey_blocked, and it signs in no more. Bounded to 16 KiB." + passkeyNote, Security: []map[string][]string{}, Parameters: []*huma.Param{origin()}, RequestBody: setupBody("OperatorPasskeyLogin"), Responses: responses("OperatorSession", 400, 401, 403, 404, 409, 413, 415, 429, 503)})
	adminsMax := 16
	adminSetup := &huma.Schema{Type: "string", Enum: []any{"done", "pending", "expired"}, Description: "done once the admin can sign in; pending while its setup link works; expired after 24 hours, or once another admin was removed or reset. An expired one needs a new link."}
	adminLogin := func(more map[string]*huma.Schema) *huma.Schema {
		out := &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"username", "setup", "setup_expires_at", "created_at"}, Properties: map[string]*huma.Schema{
			"username": username(), "setup": adminSetup, "setup_expires_at": {Type: "string", Format: "date-time", Nullable: true}, "created_at": {Type: "string", Format: "date-time"},
		}}
		for name, schema := range more {
			out.Required, out.Properties[name] = append(out.Required, name), schema
		}
		return out
	}
	schemas["OperatorAdminLogin"] = adminLogin(nil)
	schemas["OperatorAdminSetupLink"] = adminLogin(map[string]*huma.Schema{"setup_link": schemas["OperatorAdminReset"].Properties["setup_link"]})
	schemas["OperatorAdminList"] = &huma.Schema{Type: "object", AdditionalProperties: false, Required: []string{"items", "capacity"}, Properties: map[string]*huma.Schema{
		"items": {Type: "array", MaxItems: &adminsMax, Items: ref("OperatorAdminLogin"), Description: "By username."}, "capacity": {Type: "integer", Enum: []any{16}},
	}}
	schemas["OperatorAdminConfirm"] = &huma.Schema{Type: "object", AdditionalProperties: false, Description: "The acting admin's own confirmation: current_password and totp_code, or ceremony and credential. Exactly one of the two.", Properties: map[string]*huma.Schema{
		"current_password": currentPassword, "totp_code": code, "ceremony": token(),
		"credential": webauthnAnswer("The answer from navigator.credentials.get() to POST /api/v1/session/passkey-login/begin, from a passkey of the acting admin."),
	}}
	add(&huma.Operation{OperationID: "operator-admins", Method: http.MethodGet, Path: "/api/v1/session/admins", Summary: "List the admins", Description: "Needs an admin's own session. Never returns a password hash, authenticator secret or setup link.", Security: readSecurity, Responses: responses("OperatorAdminList", 401, 403, 503)})
	confirmed := " Needs the session of an admin signed in with a username, with Origin and CSRF, and that admin's own password and a current code, or its passkey: not an API token (403 token_not_allowed), not the access key (403 admin_sign_in_required), not a customer or an admin viewing as one (403 admin_only). Each try takes one from the sign-in limit (429 with Retry-After); a wrong password, code or passkey gets one answer (422 invalid_credentials), and a code or a passkey's answer works once (409 passkey_expired). Nobody changes its own login here (409 own_login), so one admin can always sign in. An admin whose own login or session ended meanwhile changes nothing (409 login_changed, 401). Bounded to 16 KiB."
	for _, op := range []struct{ id, action, summary, description, result string }{
		{"operator-add-admin", "add", "Add an admin", "Adds an admin who can do everything an admin can once the one-time setup link in the answer is used. 422 invalid_username; 409 username_taken for a customer's or an admin's username; 409 admin_limit at 16 admins.", "OperatorAdminSetupLink"},
		{"operator-admin-setup-link", "setup-link", "Make a new setup link for an admin who has not set up", "The earlier link stops working. 409 admin_ready when the admin has finished setting up; 404 admin_not_found.", "OperatorAdminSetupLink"},
		{"operator-reset-other-admin", "reset-sign-in", "Reset another admin's sign-in", "Ends that admin's password, authenticator, passkeys and sessions, and answers a one-time setup link. The setup links of other admins who are still waiting stop working in the same change: they show as expired and need a new link. 409 admin_waiting when a setup link is waiting already; 404 admin_not_found.", "OperatorAdminSetupLink"},
		{"operator-remove-admin", "remove", "Remove an admin", "Ends that admin's login, passkeys, sessions and setup link, and answers the admin as it was. The setup links of other admins who are still waiting stop working in the same change: they show as expired and need a new link. API tokens belong to the panel and stay, and customers' setup links keep working. 404 admin_not_found.", "OperatorAdminLogin"},
	} {
		add(&huma.Operation{OperationID: op.id, Method: http.MethodPost, Path: "/api/v1/session/admins/{username}/" + op.action, Summary: op.summary, Description: op.description + confirmed, Security: writeSecurity, Parameters: []*huma.Param{customerPath, origin(), csrf()}, RequestBody: setupBody("OperatorAdminConfirm"), Responses: responses(op.result, 400, 401, 403, 404, 409, 413, 415, 422, 429, 503)})
	}
	add(&huma.Operation{OperationID: "operator-people", Method: http.MethodGet, Path: "/api/v1/session/people", Summary: "List who else signs in for this customer", Description: "Needs the session of a customer's own login (403 main_login_only for a person it added, customer_only for an admin, admin_only for an admin viewing as the customer). Never returns a password hash, authenticator secret or setup link.", Security: readSecurity, Responses: responses("OperatorPeople", 401, 403, 503)})
	schemas["OperatorPersonAdd"] = &huma.Schema{Type: "object", AdditionalProperties: false, Description: "The person's name, which may be left out, and the customer's own confirmation: current_password and totp_code, or ceremony and credential. Exactly one of the two.", Properties: map[string]*huma.Schema{"name": personName}}
	for name, schema := range schemas["OperatorAdminConfirm"].Properties {
		schemas["OperatorPersonAdd"].Properties[name] = schema
	}
	ownPeople := " Needs the session of a customer's own login, with Origin and CSRF, and that login's password and a current code, or its passkey: not a person it added (403 main_login_only), not an admin (403 customer_only), not an admin viewing as the customer (403 admin_only), and not an API token (403 token_not_allowed). Each try takes one from the sign-in limit (429 with Retry-After); a wrong password, code or passkey gets one answer (422 invalid_credentials)."
	personPath := &huma.Param{Name: "username", In: "path", Required: true, Schema: personUser}
	for _, op := range []struct{ id, action, summary, description, body, result string }{
		{"operator-add-person", "add", "Add a person who signs in for this customer", "The person reaches the customer's websites once the one-time setup link in the answer is used. 422 invalid_username or invalid_name; 409 username_taken, people_limit (10) or customer_limit.", "OperatorPersonAdd", "OperatorPersonSetupLink"},
		{"operator-person-setup-link", "setup-link", "Make a new setup link for a person", "The earlier link stops working. A working login is reset: its password, authenticator, passkeys and sessions end. 404 person_not_found.", "OperatorAdminConfirm", "OperatorPersonSetupLink"},
		{"operator-remove-person", "remove", "Remove a person", "Ends the person's login, passkeys, sessions and setup link, and answers the person as they were. 404 person_not_found.", "OperatorAdminConfirm", "OperatorPerson"},
	} {
		add(&huma.Operation{OperationID: op.id, Method: http.MethodPost, Path: "/api/v1/session/people/{username}/" + op.action, Summary: op.summary, Description: op.description + ownPeople, Security: writeSecurity, Parameters: []*huma.Param{personPath, origin(), csrf()}, RequestBody: setupBody(op.body), Responses: responses(op.result, 400, 401, 403, 404, 409, 413, 415, 422, 429, 503)})
	}
	add(&huma.Operation{OperationID: "operator-revoke-other-sessions", Method: http.MethodPost, Path: "/api/v1/session/revoke-others", Summary: "Revoke all other local operator sessions", Description: "Send exactly an empty JSON object, bounded to 2048 bytes. The authorizing session is rechecked and retained under the same lock as deletion. A zero count is valid when no other session remains. All cookies for removed sessions immediately lose admission, and a restart does not bring them back. A customer's session gets and ends only its own login's sessions (a handle it does not manage answers 404 session_not_found); an admin viewing as a customer gets 403 admin_only.", Security: writeSecurity, Parameters: []*huma.Param{origin(), csrf()}, RequestBody: emptyBody, Responses: responses("OperatorSessionRevocation", 400, 401, 403, 413, 415, 503)})
	storeProblem := spec.Components.Schemas.Schema(reflect.TypeOf(huma.ErrorModel{}), true, "ErrorModel")
	for path, item := range spec.Paths {
		if !isSitePath(path) && !isAccountPath(path) && !isWizardPath(path) {
			continue
		}
		for _, op := range []*huma.Operation{item.Get, item.Post, item.Put} {
			if op == nil {
				continue
			}
			switch {
			case isAccountPath(path):
				op.Description = "Authenticated native Linux identity/home operation through a separate root broker. Domain is reserved metadata only. No web, DNS, mail or full cPanel provisioning. Suspension sets account expiry for new PAM-aware access; existing processes are unaffected. A timed-out create must be reconciled by refreshing the list before retrying."
			case isSiteDatabasePath(path):
				op.Description = "Authenticated database management for one website. The owner is the Panel helper's username for the account in the address, never a name from the request; names are <username>_<suffix>, and a name that belongs to another website answers 404 like one that does not exist. Each POST takes exactly its own keys, each once, each text, at most 4 KiB. Passwords go to the database server only: they are never stored, logged or returned, and error text is scrubbed of them. Deleting a database leaves its users in place."
			case op.OperationID == "create-wordpress-website" || op.OperationID == "create-php-website" || op.OperationID == "create-app-website":
				op.Description = "Starts a website creation job. Send one JSON object of at most 4 KiB, each key at most once. Optional quota_mib sets the initial disk limit in whole MiB from 1024 to 1048576; omit it for 1024 MiB. Invalid fields return 422 before the job starts. On 202, poll the job by ID. Job records hold no passwords."
			case !isWizardPath(path):
				op.Description = "Authenticated app-owned static website operation. Loopback only; OS accounts, DNS, TLS, PHP, mail, databases and full host backups are outside this slice."
			}
			op.Security = readSecurity
			if op.Method != http.MethodGet {
				op.Security = writeSecurity
				op.Parameters = append(op.Parameters, origin(), csrf())
			}
			if op.Responses == nil {
				op.Responses = map[string]*huma.Response{}
			}
			for _, code := range []int{401, 403, 503} {
				op.Responses[httpCode(code)] = response(http.StatusText(code)+"; non-sensitive authentication or storage error", &huma.Schema{AnyOf: []*huma.Schema{ref("OperatorProblem"), storeProblem}}, "application/problem+json")
			}
			if op.Method != http.MethodGet {
				for _, code := range []int{400, 413, 415} {
					op.Responses[httpCode(code)] = problem(code)
				}
			}
		}
	}
}

func httpCode(code int) string {
	return strconv.Itoa(code)
}
