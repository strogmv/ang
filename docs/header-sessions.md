# Header sessions and session attributes

With `auth.jwt.mode: "opaque_session_cookie"`, a session is an opaque id in the
`sid` cookie, and every browser tab of one API host shares it.

## The session is the only credential

With opaque sessions every request is checked against the session store, so
logout-all, a password change, the idle timeout or a suspension end it on the
next request. Nothing else stands in for it:

- The answer that starts a session (login, register, MFA verify, refresh,
  password change, demo and the `sessions` ops) writes the `sid` cookie and
  carries **no** token: the access and refresh fields are emptied after the
  cookie is written. The response type keeps them, so clients still compile.
- `AuthMiddleware` takes no JWT: neither `Authorization: Bearer` nor
  `?token=`. `auth.jwt.bearer_fallback: true` is refused next to
  `opaque_session_cookie` (a JWT would outlive its session by its own
  lifetime). A client that is not a browser keeps the `sid` value from
  `Set-Cookie` and sends it back as `Cookie: sid=…`. Nor does an
  `Authorization` header exempt a cookie-carrying write from the Origin check
  (`SameOriginMiddleware`).
- A WebSocket takes the same session: the cookie on the handshake, a header
  session's `X-Auth-Session` (a client that can set headers), or a ticket
  (below). No `?token=`, no `Authorization` on a checked room, and no JWT in
  the post-upgrade auth frame: a socket without a live session is closed with
  4401 (the SDK then stops reconnecting and reports the session ended).
- No session id ever goes into a URL.

Machine credentials that are not sessions (API keys checked by the operation,
signed one-time links, a provider's signature) are the operation's own and are
not affected.

## The user's session index

Logout-all and a password change find the user's sessions in a per-user
index. With Redis it is a set, `user_session_set:<user>`: a sign-in adds its id
and renews the set's expiry in one `MULTI` (`SADD` + `EXPIRE`, at least the
longest session), an ended session leaves with `SREM`, and logout-all reads and
deletes the set in one `MULTI`, so sign-ins at the same moment on any replica
are all filed and all ended. A sign-in whose id the index did not take answers
503 `SESSION_STORE_UNAVAILABLE` and its session is dropped: it would outlive
logout-all. A store given to `SetAuthSessionStore` without the set methods
(`SetAdd`, `SetRemove`, `SetMembers`, `SetTake`) keeps a JSON list under
`user_sessions:<user>`, edited under a lock that holds within one process only.
Lists a Redis store filed before it had sets are still read and ended by
logout-all until they expire.

## WebSocket tickets

A browser sends only cookies on a WebSocket handshake. A tab whose session is a
header session cannot present it there, so it buys a ticket:

```
POST /auth/ws-ticket            (auth.jwt.ws_ticket_path, default /auth/ws-ticket)
X-Auth-Session: <header session>     — or the sid cookie
→ 200 {"ticket": "…", "expiresIn": 30}   Cache-Control: no-store

GET /ws/…?ws_ticket=<ticket>    (the handshake)
```

- The ticket is 32 random bytes, stored only as its SHA-256 under
  `auth_ws_ticket:…` for 30 seconds, bound to the session it was bought with
  and to the purpose `ws`.
- Redeeming it deletes it in the same step (`GETDEL` on Redis; a mutex for the
  in-memory store), so of any number of handshakes, even on several replicas,
  one gets it. Unknown, spent or expired: 401 `WS_TICKET_INVALID`; a store
  that cannot be asked: 503.
- The handshake then **is** that session, whatever cookie the browser sends
  along; the session is checked like any request's, so a ticket of a session
  that ended since opens nothing, and the open socket is watched (4401) like a
  cookie one.
- A ticket is no credential anywhere else: not as `X-Auth-Session`, not as a
  cookie, not on an HTTP request, not to buy another ticket. Asking for one is
  not activity (a reconnecting socket must not keep an idle session alive).
- The route is mounted by `transport.RegisterWSTicketRoute(r)` when the
  project has WebSockets; the generated main calls it. The SDK's
  `WebSocketClient` buys a ticket before every connect when the tab has a
  header session (`webSocketUrlWithTicket`, exported for hand-written
  sockets); without one the cookie rides the handshake and no ticket is asked.
- The request log masks `ws_ticket` (`sensitiveName`).

## Separate sessions per tab

Every browser tab of one API host shares the `sid` cookie. Some sessions must
not share it: support access to a user's account («sign in as user»), opened
from a console that talks to the same API host in the same browser. Writing
that session as the cookie would replace (and, by SID rotation, end) the
console's own session.

## A header session

```cue
#Auth: jwt: ops: sessions: impersonation: {
	op:            "ExchangeImpersonationCode"
	access_field:  "accessToken"
	refresh_field: "refreshToken"
	credential:    "header"        // not the cookie
	session_field: "sessionToken"  // the response field the opaque id goes into
}
```

- The handler starts the session (`writeHeaderSession`) and writes no cookie.
  The response carries the opaque id in `session_field` and neither token.
- The client sends the id as the `X-Auth-Session` header. A WebSocket handshake
  can't send headers from a browser, so the tab buys a ticket with it (above);
  the id itself never goes into a URL. The generated SDK keeps the id in this
  tab's `sessionStorage` (`setHeaderAuthSession`, `getHeaderAuthSession`) and
  sends it on every request and every ticket request.
- The header is read **before** the cookie. Once present, it is the only
  credential the server looks at. A tab whose header session ended gets a 401
  `SESSION_EXPIRED`; it never quietly carries on as whoever owns the cookie.
- A header session is never accepted as the cookie, and a cookie session is
  never accepted as the header (`payload.Credential`).
- A logout from that tab (`ops.logout`) ends the header session and leaves the
  cookies alone.
- The cookie-writing operations (login, register, MFA verify, password change,
  refresh and the other `sessions` ops) refuse a request that carries a header
  session: 409 `AUTH_SESSION_HEADER_PRESENT`. Signing in over the cookie from
  such a tab would replace the other tabs' session.
- CORS allows the header (`AllowedHeaders: *`). The request log never writes
  headers, and it masks the value of every query parameter named like a
  session, token or ticket (`sensitiveName`).
- The id sits in `sessionStorage` of one tab for the session's life. Script on
  the page can read it, so a header session is only for short sessions
  (support access: an hour) of an app with a strict CSP.

## Session attributes and an early end

```cue
#Auth: jwt: {
	session_claims:       ["imp", "act"]  // kept by the session for its life
	session_expiry_claim: "sexp"          // unix seconds: the session ends then
}
```

The operation that issues a session puts these claims into the access token
(`auth.IssueAccessToken(..., extra)`). The server copies the listed ones into
the session record, so every request of the session sees them:

- `reqctx.SessionAttrs(ctx)` / `reqctx.SessionAttr(ctx, "imp")`: the
  attributes;
- `reqctx.AuthSessionHandle(ctx)`: a handle naming this session
  (`auth.SessionHandle(refreshToken)`, a hash, not a credential);
- `auth.EndSession(ctx, userID, handle)` ends exactly that session;
  `auth.SessionLive(ctx, userID, handle)` says whether it still admits requests.

`session_expiry_claim` caps the session's absolute deadline
(`X-Session-Remaining` reflects it). Nothing renews a session past it.
Additionally, give the refresh token the same expiry when filing it.

## Recording the writes of such a session

A service exposing an operation named `RecordSessionWrite` (input `method`,
`path`, `status`, `userID`, `companyID`, `sessionHandle`) is told of every
write (not GET/HEAD/OPTIONS) made in a session that has attributes, after it
was answered. The context carries the attributes. Sessions without attributes
are not wrapped at all.
