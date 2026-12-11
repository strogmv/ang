# ANG diagnostics

## Diagnostic codes

Every structured diagnostic contains a stable `code`, source location when
available, a `docsURL`, and machine-applicable `suggestedFix` entries when ANG
can determine a safe replacement.

Use the code directly:

```bash
ang doctor --code DTO_FIELD_UNKNOWN
ang build --log-format json
ang validate --json
```

Code families:

- `CUE_*`: intent loading, normalization, and policy validation. Fix the
  referenced source below `cue/`, then run `ang validate`.
- `DTO_FIELD_UNKNOWN`: a Go selector does not exist in the normalized DTO.
  Apply the `before`/`after` replacement from `suggestedFix`.
- `REPO_REF_UNKNOWN`: Go in an operation reaches `s.<X>Repo`, but no entity `X`
  has a repository (unknown name or a DTO). A repository of a real entity
  needs no `sources` entry: the service implementation gets every repository
  its operations' Go reaches.
- `MISSING_SERVICE_DEP`: an operation reaches another service — `service.Call`,
  `flow.Call`, or `s.<X>Service` in its Go (a `logic.Call` func, any flow
  argument, the impl code) — but its service does not declare `uses: ["x"]`
  on any operation, so the service implementation has no `XService` field.
  Also for `s.<X>Service` of no service (with the nearest name) and of the
  service itself (call `s.<Operation>(…)` directly).
- `OPERATION_IO_EMPTY` (warning): an operation's `input` or `output` is written
  as a struct with fields or as a reference, yet has no fields, so the request
  or response is an empty struct. Other packages are stubs while cue/api is
  evaluated (only `domain.#X` is read from cue/domain); hidden `_x` fields are
  not fields. Write the fields inline, or `{}` if it is empty on purpose.
- `REPO_FINDER_INVALID`: a finder's hand-written `sql:` and its generated
  method disagree — a `$n` without an argument or an argument the SQL never
  uses, a select list with other columns than the method scans (count,
  order), a timestamp/date/bool column scanned into a Go string without
  `::text`, a `select: "auto"` without `*`, an upsert whose `on_conflict`
  is not a unique index (docs/repositories.md).
- `HELPER_INVALID`: a shared helper (`Helpers:` in cue/api) that cannot work.
  This covers code that is not one declaration named after its key, a method
  not written `func (s *Service) name`, a name the code leaves undeclared, an
  operation that calls a method helper without `s.`, and two helpers that would
  write the same file (docs/helpers.md).
- `HELPER_UNUSED` (warning): no operation reaches the helper. An unused method
  helper is not generated at all.
- `IMPL_RESULT_SHADOWED` (warning): `impls: go:` code declares its own `resp`
  or `err`, and then a naked `return` in its scope (Go refuses it) or a
  deferred func that reads it (it sees the code's variable, not the returned
  result). Return explicitly, or rename the variable (docs/raw-go.md).
- `LOGIC_CALL_OUTER_ERR` (warning): a `logic.Call` function literal uses `err`
  without declaring it, so it sets the error variable of the generated method.
  Declare `err` in the literal (docs/raw-go.md).
- `DTO_MARKER_DEPRECATED` (warning): a `_dto: true` field. ANG does not read
  it, and as a hidden field it would pass to every entity that embeds its
  struct. The DTO marker is `@dto(only="true")` on the entity. `ang fix dto`
  rewrites the field.
- `ENTITY_WITHOUT_ID` (warning): a struct entity stored in PostgreSQL that has
  neither an `id` field nor `@dto(only="true")`. The SQL emitter gives it no
  table. Mark a shape that nothing stores as a DTO, or add an `id`.
- `REPO_FINDER_PAGED_IMPLICIT` (warning): `limit:` > 0 or a name containing
  `paginate` adds `(limit int, offset int)` to a finder; write `paged: true`.
- `SQL_INDEX_NAME_TRUNCATED` (warning): a generated index name is longer than
  63 bytes and Postgres stores its first 63. Pin that name with `name:` in the
  index, or use `target.sql_index_names: "hashed"` (docs/sql-schema.md).
- `SQL_INDEX_NAME_COLLISION` (build error): two different indexes, or an index
  and a table, would be stored under the same name; give one a `name:`.
- `SCHEMA_STALE`: the vendored schema
  (`cue.mod/pkg/github.com/strogmv/ang/cue/schema`) differs from the schema of
  the ANG ang.lock pins: run `ang schema sync` (`ang build` does it) and commit
  (docs/schema.md). A warning when the running binary is another revision.
- `SCHEMA_PROJECT_COPY` (warning): the project keeps its own copy of ANG's
  schema in `cue/schema`; import `github.com/strogmv/ang/cue/schema` instead.
- `AUTH_PUBLIC_MUTATION` (warning): an endpoint without `auth` changes state
  (POST/PUT/PATCH/DELETE, or a GET whose operation writes) and anyone can call
  it. Require a caller (`auth: {required: true}`) or say it is public on
  purpose: `auth: {public: true, reason: "..."}` (docs/http.md).
- `AUTH_PUBLIC_NO_REASON`: `auth: {public: true}` on an endpoint that changes
  state, without a `reason`. A warning by default, a build error under
  `target.auth_default: "deny"`.
- `AUTH_DEFAULT_INVALID` (build error): `target.auth_default` is neither
  `"allow"` nor `"deny"`.
- `CONFIG_LOAD_IN_OPERATION` (warning, `target.service_config` only): an
  operation's Go calls `config.Load()`; the service holds the loaded
  configuration as `s.Cfg` (docs/config.md).
- `IR_*`: canonical IR conversion, migration, or semantic validation.
- `TRANSFORMER_*` and `HOOK_*`: extension execution failures.
- `EMITTER_*`: capability resolution, output validation, or generation failure.
- `W_RAW_BODY_*`: request-body decoding. See below.

## Raw request bodies

An input field named `body` makes the generated handler read the raw HTTP body
into that string instead of decoding a JSON object into the request struct.
Clients generated from the same spec send an object, so the call fails with
`400 cannot unmarshal object into Go value of type string`.

Declare the intent on the operation instead of relying on the field name:

```cue
HandleTelegramWebhook: schema.#Operation & {
	@rawBody()
	input: {
		botId: string
		body:  string
	}
}
```

- `W_RAW_BODY_IMPLICIT`: the operation decodes a raw body only because a field
  is named `body`. Add `@rawBody()` if that is intended (webhooks, signature
  verification over exact bytes), or rename the field — `text`, `message`,
  `payload` — to decode the body as JSON.
- `W_RAW_BODY_ATTRIBUTE_IGNORED`: `@rawBody()` is declared but the input has no
  `body` field, so the attribute does nothing.
- `W_RAW_BODY_FIELDS_IGNORED`: a raw-body operation declares input fields that
  are neither the body nor path parameters. Nothing populates them.


`ang doctor --code <CODE>` is the canonical source for code-specific guidance;
it is generated from the same registry used by the compiler and CLI.
