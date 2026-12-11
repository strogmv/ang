package compiler_test

import (
	"testing"
)

// Every field of an operation's input or output is data, whatever its name:
// parseEntity skipped owner, root, owns, methods, fsm, indexes,
// bounded_context, read_model, refreshOn and ddl there as entity metadata,
// and a struct-valued `fields:` replaced the whole input (backlog 59). A
// cue/api definition used as a field type is the same kind of type.
func TestPipelineKeepsReservedNamesInOperationTypes(t *testing.T) {
	entities, services, err := runPipelineFiles(t, map[string]string{
		"cue/domain/repo.cue": `package domain

Repo: {
	owner: "repos"
	id:    string
	name:  string
	indexes: [{fields: ["name"]}]
}
`,
		"cue/api/repos.cue": `package api

#Settings: {
	owner:   string
	methods: [...string]
	ddl:     string
}

PutRepo: {
	service: "repos"
	input: {
		id:              string
		owner:           string
		root?:           bool
		owns?:           [...string]
		methods?:        [...string]
		fsm?:            string
		indexes?:        int
		bounded_context?: string
		read_model?:     string
		refreshOn?:      string
		ddl?:            string
		fields: {a: string, b: int}
		settings?:       #Settings
	}
	output: {
		ok:    bool
		owner: string
		fsm:   {state: string}
	}
}
`,
	})
	if err != nil {
		t.Fatal(err)
	}
	m := methodByName(services, "PutRepo")
	if m == nil {
		t.Fatal("no operation PutRepo")
	}
	if got, want := fieldNames(m.Input), "id:string,owner:string,root:bool,owns:[]string,methods:[]string,fsm:string,indexes:int,bounded_context:string,read_model:string,refreshOn:string,ddl:string,fields:map[string]any,settings:domain.Settings"; got != want {
		t.Errorf("PutRepo input = %s\nwant              %s", got, want)
	}
	if got, want := fieldNames(m.Output), "ok:bool,owner:string,fsm:map[string]any"; got != want {
		t.Errorf("PutRepo output = %s, want %s", got, want)
	}
	if m.Input.FSM != nil || m.Output.FSM != nil || len(m.Input.Indexes) != 0 || m.Input.AggregateRoot {
		t.Errorf("an operation type took entity metadata from its fields: input %+v", m.Input)
	}
	for _, e := range entities {
		switch e.Name {
		case "Settings":
			if got, want := fieldNames(e), "owner:string,methods:[]string,ddl:string"; got != want {
				t.Errorf("Settings = %s, want %s", got, want)
			}
		case "Repo":
			// A domain entity keeps reading them as metadata.
			if got := fieldNames(e); got != "id:string,name:string" {
				t.Errorf("Repo = %s, want id:string,name:string", got)
			}
			if e.Owner != "repos" || len(e.Indexes) != 1 {
				t.Errorf("Repo lost its metadata: owner %q, indexes %v", e.Owner, e.Indexes)
			}
		}
	}
}
