package gamepoc

import (
	"encoding/json"
	"strings"
	"testing"
)

func peopleFixture() Art {
	h := 1.7
	return Art{
		PeopleBodies: map[string]PeopleBody{
			"m-old":   {ID: "m-old", Sex: "m", AgeFrom: 50, AgeTo: 85, HeightM: 1.72, Heads: []PeopleHead{{"own", 50, 85}, {"m05", 40, 85}}, Note: "an old man"},
			"m-young": {ID: "m-young", Sex: "m", AgeFrom: 18, AgeTo: 49, HeightM: 1.82, Heads: []PeopleHead{{"own", 18, 49}, {"m05", 18, 49}}, Note: "a young man"},
		},
		Looks: map[string]PeopleLook{"look.zakhar": {ID: "look.zakhar", Body: "m-old", Caste: "copper", HeightM: &h, Head: "m05", Headgear: "helmet", HairTone: "#222222", Cloth: "#445566", Note: "a trader",
			Posture: &LookPosture{Walk: map[string]float64{"Head": -5}}}},
		PersonLooks: map[string]string{"char.zakhar": "look.zakhar"},
		PeopleRules: map[string]PeopleRule{"copper": {Caste: "copper", Bodies: map[string]int64{"m-old": 1, "m-young": 3}, Heads: map[string]int64{"own": 1, "m05": 1},
			HairTones: map[string]int64{"#222222": 2, "#553322": 1}, Cloths: map[string]int64{"#445566": 1}, HeightM: &PopulationHeight{Min: 0.96, Max: 1.04},
			Ages: []PeopleRuleAge{{FromAge: 55, HairTones: map[string]int64{"#BBBBBB": 1}}}, Headgear: "helmet", Note: "the copper workers"}},
		PersonPopulations: map[string]PersonPopulation{"char.worker": {Population: "copper", Age: 30}},
	}
}

func TestPeopleAcceptedAndProjected(t *testing.T) {
	a := peopleFixture()
	person := func(id string) bool { return id == "char.zakhar" || id == "char.worker" }
	if err := checkPeople(a, person, nil); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(clientPeople(a))
	for _, want := range []string{`"pack":"res://actors-assets/people/m-old.scn"`, `"id":"look.zakhar"`, `"head":"m05"`, `"cloth":"#445566"`,
		`"bodies":[{"id":"m-old","share":1},{"id":"m-young","share":3}]`, `"height_m":{"max":1.04,"min":0.96}`, `"from_age":55`, `"headgear":"helmet"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("client people lack %s:\n%s", want, raw)
		}
	}
	if rows := clientPersonLooks(a); len(rows) != 1 || rows[0]["look"] != "look.zakhar" {
		t.Fatalf("person looks: %v", rows)
	}
	if rows := clientPersonPopulations(a); len(rows) != 1 || rows[0]["population"] != "copper" {
		t.Fatalf("person populations: %v", rows)
	}
}

func TestPeopleRejected(t *testing.T) {
	person := func(id string) bool { return id == "char.zakhar" || id == "char.worker" }
	look := func(f func(l *PeopleLook)) func(*Art) {
		return func(a *Art) {
			l := a.Looks["look.zakhar"]
			f(&l)
			a.Looks["look.zakhar"] = l
		}
	}
	rule := func(f func(r *PeopleRule)) func(*Art) {
		return func(a *Art) {
			r := a.PeopleRules["copper"]
			f(&r)
			a.PeopleRules["copper"] = r
		}
	}
	body := func(f func(b *PeopleBody)) func(*Art) {
		return func(a *Art) {
			b := a.PeopleBodies["m-old"]
			f(&b)
			a.PeopleBodies["m-old"] = b
		}
	}
	cases := map[string]func(a *Art){
		"body sex":                  body(func(b *PeopleBody) { b.Sex = "x" }),
		"body without own head":     body(func(b *PeopleBody) { b.Heads = []PeopleHead{{"m05", 40, 85}} }),
		"body head twice":           body(func(b *PeopleBody) { b.Heads = append(b.Heads, PeopleHead{"own", 50, 85}) }),
		"body ages":                 body(func(b *PeopleBody) { b.AgeTo = 99 }),
		"body height":               body(func(b *PeopleBody) { b.HeightM = 2.6 }),
		"body without note":         body(func(b *PeopleBody) { b.Note = "" }),
		"look unknown body":         look(func(l *PeopleLook) { l.Body = "m-giant" }),
		"look caste":                look(func(l *PeopleLook) { l.Caste = "steel" }),
		"look height":               look(func(l *PeopleLook) { h := 3.0; l.HeightM = &h }),
		"look head the body lacks":  look(func(l *PeopleLook) { l.Head = "f-bald" }),
		"look headgear unknown":     look(func(l *PeopleLook) { l.Headgear = "crown" }),
		"rule headgear unknown":     rule(func(r *PeopleRule) { r.Headgear = "crown" }),
		"look cloth not a colour":   look(func(l *PeopleLook) { l.Cloth = "blue" }),
		"look hair tone not colour": look(func(l *PeopleLook) { l.HairTone = "#12" }),
		"look posture bone":         look(func(l *PeopleLook) { l.Posture = &LookPosture{Walk: map[string]float64{"Hips": 3}} }),
		"look without note":         look(func(l *PeopleLook) { l.Note = "" }),
		"person unknown":            func(a *Art) { a.PersonLooks["char.nobody"] = "look.zakhar" },
		"person look unknown":       func(a *Art) { a.PersonLooks["char.zakhar"] = "look.nobody" },
		"person twice dressed":      func(a *Art) { a.PersonPopulations["char.zakhar"] = PersonPopulation{Population: "copper", Age: 40} },
		"person rule unknown":       func(a *Art) { a.PersonPopulations["char.worker"] = PersonPopulation{Population: "gold", Age: 40} },
		"person a child":            func(a *Art) { a.PersonPopulations["char.worker"] = PersonPopulation{Population: "copper", Age: 12} },
		"rule nobody wears":         func(a *Art) { a.PeopleRules["silver"] = a.PeopleRules["copper"] },
		"rule without bodies":       rule(func(r *PeopleRule) { r.Bodies = nil }),
		"rule unknown body":         rule(func(r *PeopleRule) { r.Bodies = map[string]int64{"m-giant": 1} }),
		"rule all shares zero":      rule(func(r *PeopleRule) { r.Bodies = map[string]int64{"m-old": 0} }),
		"rule share above 100":      rule(func(r *PeopleRule) { r.Bodies = map[string]int64{"m-old": 101} }),
		"rule head not worn":        rule(func(r *PeopleRule) { r.Heads = map[string]int64{"f-bald": 1} }),
		"rule tone not colour":      rule(func(r *PeopleRule) { r.HairTones = map[string]int64{"dark": 1} }),
		"rule no cloths":            rule(func(r *PeopleRule) { r.Cloths = nil }),
		"rule height factor":        rule(func(r *PeopleRule) { r.HeightM = &PopulationHeight{Min: 0.5, Max: 1.0} }),
		"rule ages not ascending": rule(func(r *PeopleRule) {
			r.Ages = append(r.Ages, PeopleRuleAge{FromAge: 50, Cloths: map[string]int64{"#445566": 1}})
		}),
		"rule band changes nothing": rule(func(r *PeopleRule) { r.Ages = []PeopleRuleAge{{FromAge: 60}} }),
		"rule without note":         rule(func(r *PeopleRule) { r.Note = "" }),
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			a := peopleFixture()
			mutate(&a)
			if err := checkPeople(a, person, nil); err == nil {
				t.Fatalf("%s: accepted", name)
			}
		})
	}
}

func TestPeopleRuleWornByVisitors(t *testing.T) {
	a := peopleFixture()
	delete(a.PersonPopulations, "char.worker")
	person := func(id string) bool { return id == "char.zakhar" }
	if err := checkPeople(a, person, nil); err == nil {
		t.Fatal("a rule nobody wears was accepted")
	}
	v := &VisitorCatalog{Kinds: []VisitorKind{{Look: "copper"}}}
	if err := checkPeople(a, person, v); err != nil {
		t.Fatal(err)
	}
}
