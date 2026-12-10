package normalizer

import (
	"fmt"
	"strings"
	"time"

	"cuelang.org/go/cue"
)

func (n *Normalizer) LoadCodegenConfig(val cue.Value) error {
	codegen := val.LookupPath(cue.ParsePath("#Codegen"))
	if !codegen.Exists() {
		return nil
	}

	mappingVal := codegen.LookupPath(cue.ParsePath("type_mapping"))
	if mappingVal.Exists() {
		iter, _ := mappingVal.Fields()
		for iter.Next() {
			typeName := iter.Selector().String()
			v := iter.Value()

			cfg := TypeConfig{
				GoType:     getString(v, "type"),
				Package:    getString(v, "pkg"),
				SQLType:    getString(v, "sql"),
				NullHelper: getString(v, "null"),
			}
			n.TypeMapping[typeName] = cfg
		}
	}
	return nil
}

// ExtractConfig parses #AppConfig.
func (n *Normalizer) ExtractConfig(val cue.Value) (*ConfigDef, error) {
	cfgVal := val.LookupPath(cue.ParsePath("#AppConfig"))
	if !cfgVal.Exists() {
		return nil, nil
	}

	ent, err := n.parseEntity("AppConfig", cfgVal)
	if err != nil {
		return nil, err
	}
	return &ConfigDef{Fields: ent.Fields}, nil
}

// ExtractAuth parses #Auth definition from infra.
func (n *Normalizer) ExtractAuth(val cue.Value) (*AuthDef, error) {
	authVal := val.LookupPath(cue.ParsePath("#Auth"))
	if !authVal.Exists() {
		return nil, nil
	}

	jwtVal := authVal.LookupPath(cue.ParsePath("jwt"))
	if !jwtVal.Exists() {
		return nil, nil
	}

	getClaim := func(name, def string) string {
		v := jwtVal.LookupPath(cue.ParsePath("claims." + name + ".field"))
		s, _ := v.String()
		s = strings.TrimSpace(s)
		if s == "" {
			return def
		}
		return s
	}

	mode, _ := jwtVal.LookupPath(cue.ParsePath("mode")).String()
	mode = strings.TrimSpace(mode)
	bearerFallback, _ := jwtVal.LookupPath(cue.ParsePath("bearer_fallback")).Bool()
	alg, _ := jwtVal.LookupPath(cue.ParsePath("alg")).String()
	alg = strings.TrimSpace(alg)
	issuer, _ := jwtVal.LookupPath(cue.ParsePath("issuer")).String()
	issuer = strings.TrimSpace(issuer)
	audience, _ := jwtVal.LookupPath(cue.ParsePath("audience")).String()
	audience = strings.TrimSpace(audience)
	accessTTL, _ := jwtVal.LookupPath(cue.ParsePath("tokens.access_ttl")).String()
	refreshTTL, _ := jwtVal.LookupPath(cue.ParsePath("tokens.refresh_ttl")).String()
	rotation, _ := jwtVal.LookupPath(cue.ParsePath("tokens.rotation")).Bool()
	refreshStore, _ := jwtVal.LookupPath(cue.ParsePath("tokens.store")).String()
	if alg == "" {
		alg = "RS256"
	}

	service, _ := authVal.LookupPath(cue.ParsePath("service")).String()
	service = normalizeServiceName(strings.TrimSpace(service))
	loginOp, _ := jwtVal.LookupPath(cue.ParsePath("ops.login.op")).String()
	loginAccess, _ := jwtVal.LookupPath(cue.ParsePath("ops.login.access_field")).String()
	loginRefresh, _ := jwtVal.LookupPath(cue.ParsePath("ops.login.refresh_field")).String()
	registerOp, _ := jwtVal.LookupPath(cue.ParsePath("ops.register.op")).String()
	registerAccess, _ := jwtVal.LookupPath(cue.ParsePath("ops.register.access_field")).String()
	registerRefresh, _ := jwtVal.LookupPath(cue.ParsePath("ops.register.refresh_field")).String()
	demoSessionOp, _ := jwtVal.LookupPath(cue.ParsePath("ops.demo_session.op")).String()
	demoSessionAccess, _ := jwtVal.LookupPath(cue.ParsePath("ops.demo_session.access_field")).String()
	demoSessionRefresh, _ := jwtVal.LookupPath(cue.ParsePath("ops.demo_session.refresh_field")).String()
	mfaVerifyOp, _ := jwtVal.LookupPath(cue.ParsePath("ops.mfa_verify.op")).String()
	mfaVerifyAccess, _ := jwtVal.LookupPath(cue.ParsePath("ops.mfa_verify.access_field")).String()
	mfaVerifyRefresh, _ := jwtVal.LookupPath(cue.ParsePath("ops.mfa_verify.refresh_field")).String()
	refreshOp, _ := jwtVal.LookupPath(cue.ParsePath("ops.refresh.op")).String()
	refreshTokenField, _ := jwtVal.LookupPath(cue.ParsePath("ops.refresh.token_field")).String()
	refreshAccess, _ := jwtVal.LookupPath(cue.ParsePath("ops.refresh.access_field")).String()
	refreshRefresh, _ := jwtVal.LookupPath(cue.ParsePath("ops.refresh.refresh_field")).String()
	logoutOp, _ := jwtVal.LookupPath(cue.ParsePath("ops.logout.op")).String()
	logoutTokenField, _ := jwtVal.LookupPath(cue.ParsePath("ops.logout.token_field")).String()
	logoutAllOp, _ := jwtVal.LookupPath(cue.ParsePath("ops.logout_all.op")).String()
	passwordChangeOp, _ := jwtVal.LookupPath(cue.ParsePath("ops.password_change.op")).String()
	passwordChangeAccess, _ := jwtVal.LookupPath(cue.ParsePath("ops.password_change.access_field")).String()
	passwordChangeRefresh, _ := jwtVal.LookupPath(cue.ParsePath("ops.password_change.refresh_field")).String()

	var sessionClaims []string
	if it, err := jwtVal.LookupPath(cue.ParsePath("session_claims")).List(); err == nil {
		for it.Next() {
			if claim, err := it.Value().String(); err == nil && strings.TrimSpace(claim) != "" {
				sessionClaims = append(sessionClaims, strings.TrimSpace(claim))
			}
		}
	}
	sessionExpiryClaim, _ := jwtVal.LookupPath(cue.ParsePath("session_expiry_claim")).String()

	var sessionOps []AuthSessionOp
	if it, err := jwtVal.LookupPath(cue.ParsePath("ops.sessions")).Fields(); err == nil {
		for it.Next() {
			op, _ := it.Value().LookupPath(cue.ParsePath("op")).String()
			access, _ := it.Value().LookupPath(cue.ParsePath("access_field")).String()
			refresh, _ := it.Value().LookupPath(cue.ParsePath("refresh_field")).String()
			credential, _ := it.Value().LookupPath(cue.ParsePath("credential")).String()
			sessionField, _ := it.Value().LookupPath(cue.ParsePath("session_field")).String()
			if strings.TrimSpace(op) == "" {
				continue
			}
			sessionOps = append(sessionOps, AuthSessionOp{
				Op:           strings.TrimSpace(op),
				AccessField:  strings.TrimSpace(access),
				RefreshField: strings.TrimSpace(refresh),
				Credential:   strings.TrimSpace(credential),
				SessionField: strings.TrimSpace(sessionField),
			})
		}
	}

	// An opaque session is checked against the session store on every
	// request; a JWT accepted beside it is checked against nothing and outlives
	// logout-all, a password change, the idle timeout and a suspension for its
	// whole lifetime.
	if bearerFallback && mode == "opaque_session_cookie" {
		return nil, fmt.Errorf("auth.jwt.bearer_fallback: opaque_session_cookie admits a request only on a live session; a bearer JWT beside it outlives logout-all, a password change, the idle timeout and a suspension. Remove bearer_fallback: browsers send the sid cookie, other clients send it in a Cookie header (a header session: X-Auth-Session)")
	}
	wsTicketPath, err := extractWSTicketPath(jwtVal, mode)
	if err != nil {
		return nil, err
	}

	for _, so := range sessionOps {
		switch so.Credential {
		case "", "cookie":
		case "header":
			if mode != "opaque_session_cookie" {
				return nil, fmt.Errorf("auth.jwt.ops.sessions: %s has credential \"header\", which needs mode \"opaque_session_cookie\"", so.Op)
			}
			if so.SessionField == "" {
				return nil, fmt.Errorf("auth.jwt.ops.sessions: %s has credential \"header\" but no session_field to return the session in", so.Op)
			}
		default:
			return nil, fmt.Errorf("auth.jwt.ops.sessions: %s has credential %q; use \"header\" or leave it out", so.Op, so.Credential)
		}
	}

	return &AuthDef{
		Mode:                       mode,
		BearerFallback:             bearerFallback,
		Alg:                        alg,
		Issuer:                     issuer,
		Audience:                   audience,
		UserIDClaim:                getClaim("userId", "sub"),
		CompanyIDClaim:             getClaim("companyId", "cid"),
		RolesClaim:                 getClaim("roles", "roles"),
		PermissionsClaim:           getClaim("perms", "perms"),
		AccessTTL:                  strings.TrimSpace(accessTTL),
		RefreshTTL:                 strings.TrimSpace(refreshTTL),
		Rotation:                   rotation,
		RefreshStore:               strings.TrimSpace(refreshStore),
		Service:                    service,
		LoginOp:                    strings.TrimSpace(loginOp),
		LoginAccessField:           strings.TrimSpace(loginAccess),
		LoginRefreshField:          strings.TrimSpace(loginRefresh),
		RegisterOp:                 strings.TrimSpace(registerOp),
		RegisterAccessField:        strings.TrimSpace(registerAccess),
		RegisterRefreshField:       strings.TrimSpace(registerRefresh),
		DemoSessionOp:              strings.TrimSpace(demoSessionOp),
		DemoSessionAccessField:     strings.TrimSpace(demoSessionAccess),
		DemoSessionRefreshField:    strings.TrimSpace(demoSessionRefresh),
		MfaVerifyOp:                strings.TrimSpace(mfaVerifyOp),
		MfaVerifyAccessField:       strings.TrimSpace(mfaVerifyAccess),
		MfaVerifyRefreshField:      strings.TrimSpace(mfaVerifyRefresh),
		RefreshOp:                  strings.TrimSpace(refreshOp),
		RefreshTokenField:          strings.TrimSpace(refreshTokenField),
		RefreshAccessField:         strings.TrimSpace(refreshAccess),
		RefreshRefreshField:        strings.TrimSpace(refreshRefresh),
		LogoutOp:                   strings.TrimSpace(logoutOp),
		LogoutTokenField:           strings.TrimSpace(logoutTokenField),
		LogoutAllOp:                strings.TrimSpace(logoutAllOp),
		PasswordChangeOp:           strings.TrimSpace(passwordChangeOp),
		PasswordChangeAccessField:  strings.TrimSpace(passwordChangeAccess),
		PasswordChangeRefreshField: strings.TrimSpace(passwordChangeRefresh),
		SessionOps:                 sessionOps,
		SessionClaims:              sessionClaims,
		SessionExpiryClaim:         strings.TrimSpace(sessionExpiryClaim),
		WSTicketPath:               wsTicketPath,
	}, nil
}

// defaultWSTicketPath is where an opaque-session project hands out WebSocket
// tickets unless auth.jwt.ws_ticket_path says otherwise.
const defaultWSTicketPath = "/auth/ws-ticket"

// extractWSTicketPath reads auth.jwt.ws_ticket_path: the POST route that trades
// the request's session for a single-use WebSocket ticket. Only opaque
// sessions have tickets.
func extractWSTicketPath(jwtVal cue.Value, mode string) (string, error) {
	path, _ := jwtVal.LookupPath(cue.ParsePath("ws_ticket_path")).String()
	path = strings.TrimSpace(path)
	if mode != "opaque_session_cookie" {
		if path != "" {
			return "", fmt.Errorf("auth.jwt.ws_ticket_path: WebSocket tickets stand for an opaque session; they need mode \"opaque_session_cookie\"")
		}
		return "", nil
	}
	if path == "" {
		return defaultWSTicketPath, nil
	}
	if !strings.HasPrefix(path, "/") {
		return "", fmt.Errorf("auth.jwt.ws_ticket_path %q: must start with /", path)
	}
	if strings.ContainsAny(path, "{}") {
		return "", fmt.Errorf("auth.jwt.ws_ticket_path %q: a fixed route, no path parameters", path)
	}
	return path, nil
}

// ExtractSession parses #Session definition from infra.
// CUE shape:
//
//	#Session: {
//	    cookieName: "sendbox_session"   // default "session_id"
//	    ttl:        "8760h"             // optional, default 365 days
//	}
func (n *Normalizer) ExtractSession(val cue.Value) (*SessionDef, error) {
	sessVal := val.LookupPath(cue.ParsePath("#Session"))
	if !sessVal.Exists() {
		return nil, nil
	}

	cookieName, _ := sessVal.LookupPath(cue.ParsePath("cookieName")).String()
	cookieName = strings.TrimSpace(cookieName)
	if cookieName == "" {
		cookieName = "session_id"
	}

	ttlSeconds := 365 * 24 * 3600 // default 1 year
	if ttlStr, err := sessVal.LookupPath(cue.ParsePath("ttl")).String(); err == nil {
		ttlStr = strings.TrimSpace(ttlStr)
		if d, err := time.ParseDuration(ttlStr); err == nil && d > 0 {
			ttlSeconds = int(d.Seconds())
		}
	}

	return &SessionDef{
		CookieName: cookieName,
		TTLSeconds: ttlSeconds,
	}, nil
}

// ExtractRBAC parses #RBAC.
func (n *Normalizer) ExtractRBAC(val cue.Value) (*RBACDef, error) {
	rbacVal := val.LookupPath(cue.ParsePath("#RBAC"))
	if !rbacVal.Exists() {
		return n.extractRBACFromPolicy(val)
	}

	rbac := &RBACDef{
		Roles:       make(map[string][]string),
		Permissions: make(map[string]string),
	}

	rolesVal := rbacVal.LookupPath(cue.ParsePath("roles"))
	iter, _ := rolesVal.Fields()
	for iter.Next() {
		roleName := iter.Selector().String()
		var perms []string
		list, _ := iter.Value().List()
		for list.Next() {
			p, _ := list.Value().String()
			perms = append(perms, strings.Trim(p, ""))
		}
		rbac.Roles[roleName] = perms
	}

	permsVal := rbacVal.LookupPath(cue.ParsePath("permissions"))
	if permsVal.Exists() {
		pit, _ := permsVal.Fields()
		for pit.Next() {
			permName := strings.TrimSpace(strings.Trim(pit.Selector().String(), "\""))
			desc, _ := pit.Value().String()
			rbac.Permissions[permName] = strings.TrimSpace(desc)
		}
	}

	return rbac, nil
}

func (n *Normalizer) extractRBACFromPolicy(val cue.Value) (*RBACDef, error) {
	rolesVal := val.LookupPath(cue.ParsePath("Roles"))
	actionsVal := val.LookupPath(cue.ParsePath("Actions"))
	policiesVal := val.LookupPath(cue.ParsePath("Policies"))
	if !rolesVal.Exists() && !actionsVal.Exists() && !policiesVal.Exists() {
		return nil, nil
	}

	rbac := &RBACDef{
		Roles:       make(map[string][]string),
		Permissions: make(map[string]string),
	}

	allPerms := make(map[string]bool)
	actionByResource := make(map[string][]string)

	if actionsVal.Exists() {
		rIter, _ := actionsVal.Fields()
		for rIter.Next() {
			resource := strings.TrimSpace(rIter.Selector().String())
			aIter, _ := rIter.Value().Fields()
			for aIter.Next() {
				action := strings.TrimSpace(aIter.Selector().String())
				perm := resource + "." + action
				allPerms[perm] = true
				actionByResource[resource] = append(actionByResource[resource], perm)
			}
		}
	}

	if policiesVal.Exists() {
		pIter, _ := policiesVal.Fields()
		for pIter.Next() {
			roleName := strings.TrimSpace(pIter.Selector().String())
			allowVal := pIter.Value().LookupPath(cue.ParsePath("allow"))
			if !allowVal.Exists() {
				continue
			}
			list, _ := allowVal.List()
			for list.Next() {
				raw, _ := list.Value().String()
				pattern := strings.TrimSpace(raw)
				if pattern == "*" {
					for perm := range allPerms {
						rbac.Roles[roleName] = append(rbac.Roles[roleName], perm)
					}
					continue
				}
				if strings.HasSuffix(pattern, ".*") {
					resource := strings.TrimSuffix(pattern, ".*")
					rbac.Roles[roleName] = append(rbac.Roles[roleName], actionByResource[resource]...)
					continue
				}
				rbac.Roles[roleName] = append(rbac.Roles[roleName], pattern)
				allPerms[pattern] = true
			}
		}
	}

	for perm := range allPerms {
		rbac.Permissions[perm] = ""
	}

	return rbac, nil
}

// ExtractNotificationMuting parses #NotificationMuting from infra.
