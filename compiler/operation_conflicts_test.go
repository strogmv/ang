package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Item 83 of docs/tech-debt-backlog.md: two operations on one route (a
// WebSocket is a GET; path parameter names do not tell routes apart), or
// operationIds that only differ in case, gave an OpenAPI document with a
// duplicate key or operationIds case-blind tools merge, a router that
// serves one of them, and no error.
func TestSemanticPhasesRefuseOperationConflicts(t *testing.T) {
	const api = `package api

GetUser: {
	service: "user"
	input: {id: string}
	output: {email: string}
}

FindUser: {
	service: "user"
	input: {userId: string}
	output: {email: string}
}

getUser: {
	service: "user"
	input: {id: string}
	output: {email: string}
}

WatchUsers: {
	service: "user"
	input: {}
	output: {}
}

HTTP: {
	GetUser: {method: "GET", path: "/users/{id}"}
	FindUser: {method: "GET", path: "/users/{userId}"}
	getUser: {method: "POST", path: "/users/{id}/get"}
	WatchUsers: {method: "WS", path: "/users"}
}
`
	base := copyMinimalProject(t)
	if err := os.WriteFile(filepath.Join(base, "cue", "api", "conflicts.cue"), []byte(api), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := RunSemanticPhasesWithOptions(base, PipelineOptions{})
	if err == nil {
		t.Fatal("expected OPERATION_CONFLICT, the build went on")
	}
	var ce *ContractError
	if !asContractError(err, &ce) || ce.Code != ErrCodeOperationConflict {
		t.Fatalf("expected ContractError %s, got %#v", ErrCodeOperationConflict, err)
	}
	msg := err.Error()
	for _, want := range []string{
		"GET /users/{userId} (FindUser) and GET /users/{id} (GetUser) are one route",
		"GET /users (ListUsers) and WS /users (WatchUsers) are one route",
		"operationIds GetUser and getUser differ only in case",
		"conflicts.cue:",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error does not mention %q:\n%s", want, msg)
		}
	}
}

// Distinct routes and names pass: other methods on one path, other paths.
func TestSemanticPhasesAcceptDistinctOperations(t *testing.T) {
	const api = `package api

GetUser: {
	service: "user"
	input: {id: string}
	output: {email: string}
}

UpdateUser: {
	service: "user"
	input: {id: string, email: string}
	output: {ok: bool}
}

GetUserByEmail: {
	service: "user"
	input: {email: string}
	output: {id: string}
}

HTTP: {
	GetUser: {method: "GET", path: "/users/{id}"}
	UpdateUser: {method: "PUT", path: "/users/{id}"}
	GetUserByEmail: {method: "GET", path: "/users/by-email/{email}"}
}
`
	base := copyMinimalProject(t)
	if err := os.WriteFile(filepath.Join(base, "cue", "api", "distinct.cue"), []byte(api), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RunSemanticPhasesWithOptions(base, PipelineOptions{}); err != nil {
		t.Fatal(err)
	}
}
