package gamepoc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"cuelang.org/go/cue"
)

// Story memory (doc 103 step 1, owner 20.11; design/dialogue/memory-v1): conversations are not linked to each other but
// through the world's memory — facts (what happened, who knows it), the hero's topics (what he learned in talk) and
// interjections (a person who knows a fresh fact says it first in any conversation of his). One condition and effect
// language (When, Do) serves conversations, voices and interjections; one server executor runs every conversation
// (templates/conversation.go.tmpl). Here: reading, the checks that keep the links whole (checkMemory) and the links page.

// Memory is world.memory.
type Memory struct {
	AutoTalks          map[string][]storyAutoTalk[When]  `json:"auto_talks,omitempty"`
	Arrivals           map[string]storyArrival[When, Do] `json:"arrivals,omitempty"`
	Quests             map[string][]string               `json:"quests"`
	Rules              []storyRule[When, Do]             `json:"rules,omitempty"`
	Gatherings         []storyGathering[When]            `json:"gatherings,omitempty"`
	PlacementVersions  map[string]int                    `json:"placement_versions,omitempty"`
	BackfillPlacements []string                          `json:"backfill_placements,omitempty"`
	MigratePlacements  []storyPlacementMigration         `json:"migrate_placements,omitempty"`
	Facts              map[string]*MemoryFact            `json:"facts"`
	Topics             map[string]*MemoryTopic           `json:"topics"`
	Interjections      []Interjection                    `json:"interjections"`
	InterjectionRules  struct {
		FreshDays   int     `json:"fresh_days"`
		HeardBelief float64 `json:"heard_belief"`
	} `json:"interjection_rules"`
	Talks   []MemoryTalk       `json:"talks"`
	Trade   MemoryTrade        `json:"trade"`
	Journal *storyJournalRules `json:"journal,omitempty"`
}

// MemoryTrade is trade inside a talk (owner 21.11): an answer marked trade lists the person's goods as numbered rows of
// the conversation column. Rows is how many numbered rows fit (a longer list pages); the rest are text keys of its own
// rows, of the summary above them and of what the stall trade says (a peddler's trade words its own).
type MemoryTrade struct {
	ColumnMax     int    `json:"column_max"`
	BuybackScreen bool   `json:"buyback_screen"`
	Rows          int    `json:"rows"`
	More          string `json:"more"`
	Prev          string `json:"prev"`
	Done          string `json:"done"`
	Sell          string `json:"sell"`
	Buy           string `json:"buy"`
	Balance       string `json:"balance"`
	Cash          string `json:"cash"`
	Load          string `json:"load"`
	Count         string `json:"count"`
	Mass          string `json:"mass"`
	Bought        string `json:"bought"`
	Short         string `json:"short"`
	Gone          string `json:"gone"`
	Failed        string `json:"failed"`
	Closed        string `json:"closed"`
	Away          string `json:"away"`
	Empty         string `json:"empty"`
	Nothing       string `json:"nothing"`
}

// MemoryFact is one significant event of the hero's story, defined ahead like an item (doc 103 §1).
type MemoryFact struct {
	ReplaceArgs bool                `json:"replace_args,omitempty"`
	Visibility  string              `json:"visibility"`
	Recorded    bool                `json:"recorded"`
	MemoryDays  int                 `json:"memory_days"`
	Args        map[string][]string `json:"args"`
	KnownBy     []string            `json:"known_by"`
	// RallyWitness names a rule of world.rally_scene ("ranks" or "post"): ANG adds the people it works out to KnownBy (rally_scene.go).
	RallyWitness      string   `json:"rally_witness,omitempty"`
	SightCells        int      `json:"sight_cells"`
	HearingCells      int      `json:"hearing_cells"`
	Rumour            bool     `json:"rumour"`
	Journal           string   `json:"journal,omitempty"`
	LegacyParticipant bool     `json:"legacy_participant,omitempty"`
	RecordAccess      string   `json:"record_access,omitempty"`
	Refutes           string   `json:"refutes,omitempty"`
	Mention           string   `json:"mention,omitempty"`
	ExternalWriters   []string `json:"external_writers"`
	ExternalReaders   []string `json:"external_readers"`
	OnTrade           *struct {
		Seller string            `json:"seller"`
		Args   map[string]string `json:"args"`
	} `json:"on_trade,omitempty"`
}

// MemoryTopic is a piece of knowledge the hero heard in talk; it opens answers elsewhere (doc 103 §2).
type MemoryTopic struct {
	Journal      string   `json:"journal"`
	FromBarks    []string `json:"from_barks"`
	HearingCells int      `json:"hearing_cells"`
	// who gives the topic outside conversations and barks (the hero's personal file: his past at a new game), with why
	ExternalWriters []string `json:"external_writers"`
	ExternalReaders []string `json:"external_readers"`
}

// Interjection: a short line a person says first in any conversation of his when he knows a fresh fact (doc 103 §4.3).
type Interjection struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	Fact    string `json:"fact"`
	Speaker string `json:"speaker"`
	Belief  string `json:"belief"`
	When    *When  `json:"when,omitempty"`
	Do      []Do   `json:"do"`
	Voice   *struct {
		Skill   string `json:"skill"`
		AtLeast int    `json:"at_least"`
		Text    string `json:"text"`
		When    *When  `json:"when,omitempty"`
	} `json:"voice,omitempty"`
	Waits string `json:"waits,omitempty"`
}

// MemoryTalk: who opens a shared conversation, and whether only when he has something to say (news).
type MemoryTalk struct {
	When         *When    `json:"when,omitempty"`
	Conversation string   `json:"conversation"`
	People       []string `json:"people"`
	Open         string   `json:"open"`
	// the talk of everyone else the hero can address (a person no talk names); one talk at most
	Others bool `json:"others"`
}

// KnownFactWhen asks for one person's knowledge, with an optional belief threshold.
type KnownFactWhen struct {
	Who     string  `json:"who"`
	Fact    string  `json:"fact"`
	AtLeast float64 `json:"at_least,omitempty"`
}

// When is a condition: every field set holds; Any — one of; Not — negation.
type When struct {
	TrainBerth string `json:"train_berth,omitempty"`
	// HelmetWorn: the hero wears a helmet with a visor (the visor command's own condition)
	HelmetWorn   bool            `json:"helmet_worn,omitempty"`
	DeckPhase    *storyDeckPhase `json:"deck_phase,omitempty"`
	FileTrait    string          `json:"file_trait,omitempty"`
	FileStrength string          `json:"file_strength,omitempty"`
	Quest        *storyQuestStep `json:"quest,omitempty"`
	Hour         *storyHours     `json:"hour,omitempty"`
	Present      *storyPresence  `json:"present,omitempty"`
	HeroAt       *storyLocation  `json:"hero_at,omitempty"`
	CRDMinor     int64           `json:"crd_minor_at_least,omitempty"`
	Placement    string          `json:"placement,omitempty"`
	Fact         *FactWhen       `json:"fact,omitempty"`
	NotFact      string          `json:"not_fact,omitempty"`
	Topic        string          `json:"topic,omitempty"`
	NotTopic     string          `json:"not_topic,omitempty"`
	Knows        *KnownFactWhen  `json:"knows,omitempty"`
	Trust        *struct {
		Who     string   `json:"who"`
		AtLeast *float64 `json:"at_least,omitempty"`
		Below   *float64 `json:"below,omitempty"`
	} `json:"trust,omitempty"`
	Skill *struct {
		ID      string `json:"id"`
		AtLeast int    `json:"at_least"`
	} `json:"skill,omitempty"`
	Day *struct {
		From int `json:"from,omitempty"`
		To   int `json:"to,omitempty"`
	} `json:"day,omitempty"`
	Asked       string    `json:"asked,omitempty"`
	NotAsked    string    `json:"not_asked,omitempty"`
	Voiced      string    `json:"voiced,omitempty"`
	Entry       string    `json:"entry,omitempty"`
	Interjected *bool     `json:"interjected,omitempty"`
	Speaker     []string  `json:"speaker,omitempty"`
	Caste       []string  `json:"caste,omitempty"`
	Item        *WhenItem `json:"item,omitempty"`
	World       string    `json:"world,omitempty"`
	SeenBy      string    `json:"seen_by,omitempty"`
	NotSeenBy   string    `json:"not_seen_by,omitempty"`
	Any         []When    `json:"any,omitempty"`
	Not         *When     `json:"not,omitempty"`
}

// FactWhen: the fact was written (with these arguments, recently, or first before today). CUE allows the bare id.
type FactWhen struct {
	Today             bool              `json:"today,omitempty"`
	CalendarDaysSince int               `json:"calendar_days_since,omitempty"`
	HoursSince        int               `json:"hours_since,omitempty"`
	ID                string            `json:"id"`
	Args              map[string]string `json:"args,omitempty"`
	WithinHours       int               `json:"within_hours,omitempty"`
	BeforeToday       bool              `json:"before_today,omitempty"`
}

func (f *FactWhen) UnmarshalJSON(b []byte) error {
	var id string
	if err := json.Unmarshal(b, &id); err == nil {
		*f = FactWhen{ID: id}
		return nil
	}
	type plain FactWhen
	var p plain
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		return err
	}
	*f = FactWhen(p)
	return nil
}

type WhenItem struct {
	Held             bool     `json:"held,omitempty"`
	Owner            string   `json:"owner"`
	Item             string   `json:"item"`
	ConditionBelow   *float64 `json:"condition_below,omitempty"`
	ConditionAtLeast *float64 `json:"condition_at_least,omitempty"`
}

// Do is one effect, with an optional condition.
type Do struct {
	ResumeRoutine      string                   `json:"resume_routine,omitempty"`
	DeckRide           string                   `json:"deck_ride,omitempty"`
	DeckWith           []string                 `json:"deck_with,omitempty"`
	RatingLoss         int64                    `json:"rating_loss,omitempty"`
	Quest              *storyQuestStep          `json:"quest,omitempty"`
	Transfer           *storyTransfer           `json:"transfer,omitempty"`
	RemovePlacement    string                   `json:"remove_placement,omitempty"`
	PlacementCondition *storyPlacementCondition `json:"placement_condition,omitempty"`
	RevealNode         string                   `json:"reveal_node,omitempty"`
	When               *When                    `json:"when,omitempty"`
	Fact               string                   `json:"fact,omitempty"`
	Args               map[string]string        `json:"args,omitempty"`
	Topic              string                   `json:"topic,omitempty"`
	Learn              string                   `json:"learn,omitempty"`
	Trust              *struct {
		Who   string  `json:"who"`
		Delta float64 `json:"delta"`
	} `json:"trust,omitempty"`
	GiveItem *struct {
		Item string `json:"item"`
		From string `json:"from"`
	} `json:"give_item,omitempty"`
	ItemCondition *struct {
		Owner string  `json:"owner"`
		Item  string  `json:"item"`
		Set   float64 `json:"set"`
	} `json:"item_condition,omitempty"`
	// Visor moves the hero's visor glass, "up" or "down" (the rally's choices); refused with no helmet on, as the V key is.
	Visor string `json:"visor,omitempty"`
}

// Conversation is world.conversations[id] (#Conversation).
// StoryStart binds the normal file-confirmation entry point to an authored event.
type StoryStart struct {
	Promotions   map[string]StoryPromotion `json:"promotions,omitempty"`
	Scenario     string                    `json:"scenario"`
	Conversation string                    `json:"conversation"`
	Speaker      string                    `json:"speaker"`
	Level        string                    `json:"level"`
	At           storyCell                 `json:"at"`
	Marks        []storyCell               `json:"marks,omitempty"`
	HeroStatus   string                    `json:"hero_status"`
	StatusFact   string                    `json:"status_fact"`
	AbilityFact  string                    `json:"ability_fact"`
	// how a new game begins: "story" (the file, the lineup) or "test_bridge" (straight onto TestLevel, start_mode.cue)
	Mode      string `json:"mode"`
	TestLevel string `json:"test_level"`
	// the kind of that level: "pieces" (a painted-pieces level) or "builder" (a frozen level of the level builder)
	TestKind string `json:"test_kind"`
}

// StoryTestInteract is one touchable thing of the test level (start_mode.cue, world.test_touch).
type StoryTestInteract struct {
	Use  string         `json:"use"`
	Exit *StoryTestExit `json:"exit,omitempty"`
}

// StoryTestExit is where the test level's exit leads: a new game of Scenario that must start in Level (the server checks it).
type StoryTestExit struct {
	Scenario string `json:"scenario"`
	Level    string `json:"level"`
}

type StoryPromotion struct {
	Status string `json:"status"`
	Fact   string `json:"fact"`
}

type Conversation struct {
	StageLevel    string            `json:"stage_level,omitempty"`
	NamedSpeakers map[string]string `json:"named_speakers,omitempty"`
	ID            string            `json:"id"`
	Event         bool              `json:"event"`
	Speakers      []string          `json:"speakers"`
	Reach         int               `json:"reach"`
	// the talk's clock (owner 21.11): while the column is open the world waits; these are real seconds of the open talk
	AnswerSeconds int                   `json:"answer_seconds,omitempty"`
	LingerSeconds int                   `json:"linger_seconds"`
	Entries       []ConvEntry           `json:"entries"`
	Nodes         map[string]*ConvNode  `json:"nodes"`
	Events        map[string]*ConvEvent `json:"events"`
	Waits         string                `json:"waits,omitempty"`
}
type ConvEntry struct {
	Do             []Do       `json:"do,omitempty"`
	NoInterjection bool       `json:"no_interjection,omitempty"`
	ID             string     `json:"id"`
	When           *When      `json:"when,omitempty"`
	Node           string     `json:"node"`
	Lines          []ConvLine `json:"lines"`
}
type ConvNode struct {
	TailLines     []ConvLine           `json:"tail_lines,omitempty"`
	KeepStage     bool                 `json:"keep_stage,omitempty"`
	Stage         map[string]storyCell `json:"stage,omitempty"`
	Do            []Do                 `json:"do,omitempty"`
	AfterDecision bool                 `json:"after_decision,omitempty"`
	// Beat is what the scene around the talk does while the node is on (the rally: ranks, portrait, camera, HUD); checked by ApplyRallyWitnesses.
	Beat    *ConvBeat    `json:"beat,omitempty"`
	Lines   []ConvLine   `json:"lines"`
	Voices  []ConvVoice  `json:"voices"`
	Options []ConvOption `json:"options"`
}
type ConvVariant struct {
	When When   `json:"when"`
	Text string `json:"text"`
}
type ConvLine struct {
	Actors   map[string]string `json:"actors,omitempty"`
	Speaker  string            `json:"speaker"`
	Text     string            `json:"text"`
	When     *When             `json:"when,omitempty"`
	Variants []ConvVariant     `json:"variants"`
}
type ConvVoice struct {
	ID       string        `json:"id"`
	Skill    string        `json:"skill"`
	AtLeast  int           `json:"at_least"`
	Text     string        `json:"text"`
	When     *When         `json:"when,omitempty"`
	Variants []ConvVariant `json:"variants"`
	Do       []Do          `json:"do"`
}
type ConvOption struct {
	Continue      bool           `json:"continue,omitempty"`
	ID            string         `json:"id"`
	Text          string         `json:"text"`
	Variants      []ConvVariant  `json:"variants"`
	When          *When          `json:"when,omitempty"`
	Once          bool           `json:"once"`
	Replaces      string         `json:"replaces,omitempty"`
	Reply         []ConvLine     `json:"reply"`
	Do            []Do           `json:"do"`
	Next          string         `json:"next,omitempty"`
	FollowUp      string         `json:"follow_up,omitempty"`
	KeepUsedCheck bool           `json:"keep_used_check,omitempty"`
	Close         string         `json:"close,omitempty"`
	Trade         bool           `json:"trade"`
	Check         *DialogueCheck `json:"check,omitempty"`
	Fail          *ConvFail      `json:"fail,omitempty"`
}
type ConvFail struct {
	Reply []ConvLine `json:"reply"`
	Do    []Do       `json:"do"`
	Next  string     `json:"next,omitempty"`
	Close string     `json:"close,omitempty"`
}
type ConvEvent struct {
	Lines []ConvLine `json:"lines"`
	Do    []Do       `json:"do"`
	Close string     `json:"close"`
}

func decodeStrict(v cue.Value, where string, out any) error {
	raw, err := v.MarshalJSON()
	if err != nil {
		return fmt.Errorf("%s: %w", where, err)
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return fmt.Errorf("%s: %w", where, err)
	}
	return nil
}

func readMemory(world cue.Value) (*Memory, map[string]*Conversation, error) {
	var m *Memory
	if v := world.LookupPath(cue.ParsePath("memory")); v.Exists() {
		m = &Memory{}
		if err := decodeStrict(v, "world.memory", m); err != nil {
			return nil, nil, err
		}
	}
	var convs map[string]*Conversation
	if v := world.LookupPath(cue.ParsePath("conversations")); v.Exists() {
		if err := decodeStrict(v, "world.conversations", &convs); err != nil {
			return nil, nil, err
		}
	}
	if len(convs) > 0 && m == nil {
		return nil, nil, fmt.Errorf("world.conversations: conversations need world.memory")
	}
	return m, convs, nil
}

var memoryWord = regexp.MustCompile(`^[a-z_]+$`)
var memoryScriptID = regexp.MustCompile(`^[0-9]{2}$`)

func readMemoryScripts(gameRoot string) (map[string]string, error) {
	files, err := filepath.Glob(filepath.Join(gameRoot, "design", "dialogue", "scripts", "[0-9][0-9]-*.md"))
	if err != nil {
		return nil, err
	}
	ids := map[string]string{}
	for _, file := range files {
		name := filepath.Base(file)
		id := name[:2]
		if ids[id] != "" {
			return nil, fmt.Errorf("dialogue scripts: duplicate id %s", id)
		}
		ids[id] = name
	}
	return ids, nil
}

// memoryLinks: who writes and who reads every fact and topic, and what every conversation opens and closes; the checks
// fill it and the links page shows it.
type memoryLinks struct {
	factWriters, factReaders, topicWriters, topicReaders map[string][]string
	factSeen, topicSeen                                  map[string]bool
	factScripts, topicScripts                            map[string][]string
	opened                                               map[string]string
	closes                                               map[string][]string
	people                                               map[string][]string
}

func (l *memoryLinks) add(m map[string][]string, id, where string) {
	for _, w := range m[id] {
		if w == where {
			return
		}
	}
	m[id] = append(m[id], where)
}

// memoryChecker holds what the checks look ids up in.
type memoryChecker struct {
	c        *Compiled
	m        *Memory
	persons  map[string]bool
	castes   map[string]bool
	links    *memoryLinks
	messages map[string]bool
	writers  []memoryWriter
}

// Reader kinds are independent of their labels on the links page.
type memoryReaderKind uint8

const (
	memoryHidden memoryReaderKind = iota
	memorySeen
)

func memoryReader(reader string) memoryReaderKind {
	for _, prefix := range []string{"условие: ", "ждёт: ", "слух, шаг 2: ", "вне: "} {
		if strings.HasPrefix(reader, prefix) {
			return memoryHidden
		}
	}
	return memorySeen
}
func (k *memoryChecker) read(fact bool, id, reader string) {
	if fact {
		k.links.add(k.links.factReaders, id, reader)
		if memoryReader(reader) == memorySeen {
			k.links.factSeen[id] = true
		}
	} else {
		k.links.add(k.links.topicReaders, id, reader)
		if memoryReader(reader) == memorySeen {
			k.links.topicSeen[id] = true
		}
	}
}

func (k *memoryChecker) externalReader(where, id, reader string, fact bool) error {
	if memoryScriptID.MatchString(reader) {
		if k.c.memoryScripts[reader] == "" {
			return fmt.Errorf("%s: unknown external reader script %s", where, reader)
		}
		if fact {
			k.links.add(k.links.factScripts, id, reader)
			k.links.add(k.links.factReaders, id, "сценарий "+reader)
		} else {
			k.links.add(k.links.topicScripts, id, reader)
			k.links.add(k.links.topicReaders, id, "сценарий "+reader)
		}
	} else {
		if fact {
			k.links.add(k.links.factReaders, id, "вне: "+reader)
		} else {
			k.links.add(k.links.topicReaders, id, "вне: "+reader)
		}
	}
	return nil
}

type memoryWriter struct {
	fact, topic, where string
	gates              []*When
	conv               *Conversation
	node               string
}

// Reachability grows to a fixed point. A negated fact may hold before it is written;
// a positive fact must have some possible writer. Any keeps alternative routes alive.
func memoryPossible(w *When, facts, topics map[string]bool) (yes, no bool) {
	if w == nil {
		return true, false
	}
	yes = true
	add := func(y, n bool) { yes = yes && y; no = no || n }
	if w.Fact != nil {
		add(facts[w.Fact.ID], true)
	}
	if w.NotFact != "" {
		add(true, facts[w.NotFact])
	}
	if w.Topic != "" {
		add(topics[w.Topic], true)
	}
	if w.NotTopic != "" {
		add(true, topics[w.NotTopic])
	}
	if w.Knows != nil {
		add(facts[w.Knows.Fact], true)
	}
	if len(w.Any) > 0 {
		y, n := false, true
		for i := range w.Any {
			a, b := memoryPossible(&w.Any[i], facts, topics)
			y = y || a
			n = n && b
		}
		add(y, n)
	}
	if w.Not != nil {
		a, b := memoryPossible(w.Not, facts, topics)
		add(b, a)
	}
	// Other world/skill/item conditions may be either true or false.
	if w.Trust != nil || w.Skill != nil || w.Day != nil || w.Asked != "" || w.NotAsked != "" || w.Voiced != "" || w.Entry != "" || w.Interjected != nil || len(w.Speaker) > 0 || len(w.Caste) > 0 || w.Item != nil || w.World != "" || w.TrainBerth != "" || w.HelmetWorn || w.DeckPhase != nil || w.SeenBy != "" || w.NotSeenBy != "" {
		no = true
	}
	return
}
func memoryNodePossible(c *Conversation, node string, facts, topics map[string]bool) bool {
	seen := map[string]bool{}
	queue := []string{}
	for _, e := range c.Entries {
		if yes, _ := memoryPossible(e.When, facts, topics); yes && !seen[e.Node] {
			seen[e.Node] = true
			queue = append(queue, e.Node)
		}
	}
	if node == "" {
		return len(queue) > 0
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if id == node {
			return true
		}
		for _, o := range c.Nodes[id].Options {
			if yes, _ := memoryPossible(o.When, facts, topics); !yes {
				continue
			}
			for _, next := range []string{o.Next, o.FollowUp, failNext(o)} {
				if next != "" && !seen[next] {
					seen[next] = true
					queue = append(queue, next)
				}
			}
		}
	}
	return false
}
func (k *memoryChecker) checkWriters() error {
	facts, topics := map[string]bool{}, map[string]bool{}
	for id, ws := range k.links.factWriters {
		for _, w := range ws {
			if strings.HasPrefix(w, "вне: ") || strings.HasPrefix(w, "покупка у ") || strings.HasPrefix(w, "встреча:") {
				facts[id] = true
			}
		}
	}
	for id, ws := range k.links.topicWriters {
		for _, w := range ws {
			if strings.HasPrefix(w, "вне: ") || strings.HasPrefix(w, "услышанный барк ") {
				topics[id] = true
			}
		}
	}
	possible := func(w memoryWriter) bool {
		if w.conv != nil && !memoryNodePossible(w.conv, w.node, facts, topics) {
			return false
		}
		for _, gate := range w.gates {
			if yes, _ := memoryPossible(gate, facts, topics); !yes {
				return false
			}
		}
		return true
	}
	for changed := true; changed; {
		changed = false
		for _, w := range k.writers {
			if possible(w) {
				if w.fact != "" && !facts[w.fact] {
					facts[w.fact] = true
					changed = true
				}
				if w.topic != "" && !topics[w.topic] {
					topics[w.topic] = true
					changed = true
				}
			}
		}
	}
	for _, w := range k.writers {
		if !possible(w) {
			missing := []string{}
			for _, id := range sortedKeys(k.m.Facts) {
				if !facts[id] {
					missing = append(missing, id)
				}
			}
			for _, id := range sortedKeys(k.m.Topics) {
				if !topics[id] {
					missing = append(missing, id)
				}
			}
			sort.Strings(missing)
			return fmt.Errorf("%s: writer cannot run; requires unwritten fact or topic: %s", w.where, strings.Join(missing, ", "))
		}
	}
	return nil
}

func (k *memoryChecker) text(where, key string) error {
	if key == "" || !k.messages[key] {
		return fmt.Errorf("%s: missing localization %q", where, key)
	}
	return nil
}

func (k *memoryChecker) person(where, id string, self bool) error {
	if id == "self" && self {
		return nil
	}
	if !k.persons[id] {
		return fmt.Errorf("%s: unknown person %q", where, id)
	}
	return nil
}

// factArgs: every argument the fact declares, with one of its values; nothing it does not declare.
func (k *memoryChecker) factArgs(where, fact string, args map[string]string, all bool) error {
	f := k.m.Facts[fact]
	for name, value := range args {
		values, ok := f.Args[name]
		if !ok {
			return fmt.Errorf("%s: fact %s has no argument %s", where, fact, name)
		}
		found := false
		for _, v := range values {
			found = found || v == value
		}
		if !found {
			return fmt.Errorf("%s: fact %s argument %s has no value %q", where, fact, name, value)
		}
	}
	if all {
		for name := range f.Args {
			if _, ok := args[name]; !ok {
				return fmt.Errorf("%s: writing fact %s needs its argument %s", where, fact, name)
			}
		}
	}
	return nil
}

// convScope is a conversation the condition lives in (nil for an interjection): its answers, voices and entries.
type convScope struct {
	id                       string
	options, voices, entries map[string]bool
	self                     bool
	conv                     *Conversation
	node                     string
}

func (k *memoryChecker) when(where string, w *When, s *convScope, reader string) error {
	if w == nil {
		return nil
	}
	if w.FileTrait != "" || w.FileStrength != "" {
		file := k.c.HeroFile
		if file == nil {
			return fmt.Errorf("%s: a file condition needs world.hero_file", where)
		}
		if w.FileTrait != "" && !slices.ContainsFunc(file.Traits, func(t HeroFileTrait) bool { return t.ID == w.FileTrait }) {
			return fmt.Errorf("%s: unknown file trait %s", where, w.FileTrait)
		}
		if w.FileStrength != "" && !slices.Contains(file.Skills, w.FileStrength) {
			return fmt.Errorf("%s: unknown file strength %s", where, w.FileStrength)
		}
	}
	fact := func(id string) error {
		if k.m.Facts[id] == nil {
			return fmt.Errorf("%s: unknown fact %s", where, id)
		}
		k.read(true, id, reader)
		return nil
	}
	topic := func(id string) error {
		if k.m.Topics[id] == nil {
			return fmt.Errorf("%s: unknown topic %s", where, id)
		}
		k.read(false, id, reader)
		return nil
	}
	if err := k.storyWhen(where, w); err != nil {
		return err
	}
	if w.Fact != nil {
		if err := fact(w.Fact.ID); err != nil {
			return err
		}
		if err := k.factArgs(where, w.Fact.ID, w.Fact.Args, false); err != nil {
			return err
		}
	}
	if w.NotFact != "" {
		if err := fact(w.NotFact); err != nil {
			return err
		}
	}
	for _, id := range []string{w.Topic, w.NotTopic} {
		if id != "" {
			if err := topic(id); err != nil {
				return err
			}
		}
	}
	if w.Knows != nil {
		if w.Knows.Who != "hero" {
			if err := k.person(where, w.Knows.Who, s != nil && s.self); err != nil {
				return err
			}
		}
		if w.Knows.AtLeast < 0 || w.Knows.AtLeast > 1 {
			return fmt.Errorf("%s: belief threshold outside (0,1]", where)
		}
		if err := fact(w.Knows.Fact); err != nil {
			return err
		}
	}
	if w.Trust != nil {
		if err := k.person(where, w.Trust.Who, s != nil && s.self); err != nil {
			return err
		}
		if w.Trust.AtLeast == nil && w.Trust.Below == nil {
			return fmt.Errorf("%s: a trust condition needs at_least or below", where)
		}
	}
	if w.Skill != nil {
		if k.c.DialogueRules == nil {
			return fmt.Errorf("%s: a skill condition needs world.dialogue_rules", where)
		}
		if _, ok := k.c.DialogueRules.Skills[w.Skill.ID]; !ok {
			return fmt.Errorf("%s: unknown skill %s", where, w.Skill.ID)
		}
	}
	if w.Day != nil && (w.Day.From == 0 && w.Day.To == 0 || w.Day.To != 0 && w.Day.To < w.Day.From) {
		return fmt.Errorf("%s: an empty day range", where)
	}
	inScope := func(kind, id string, set func(*convScope) map[string]bool) error {
		if id == "" {
			return nil
		}
		if s == nil || !set(s)[id] {
			return fmt.Errorf("%s: %s %q is not of this conversation", where, kind, id)
		}
		return nil
	}
	for _, check := range []struct {
		kind, id string
		set      func(*convScope) map[string]bool
	}{
		{"answer", w.Asked, func(s *convScope) map[string]bool { return s.options }},
		{"answer", w.NotAsked, func(s *convScope) map[string]bool { return s.options }},
		{"voice", w.Voiced, func(s *convScope) map[string]bool { return s.voices }},
		{"entry", w.Entry, func(s *convScope) map[string]bool { return s.entries }},
	} {
		if err := inScope(check.kind, check.id, check.set); err != nil {
			return err
		}
	}
	if (len(w.Speaker) > 0 || len(w.Caste) > 0 || w.Interjected != nil) && (s == nil || !s.self) {
		return fmt.Errorf("%s: speaker, caste and interjected need a conversation opened with a person", where)
	}
	for _, id := range w.Speaker {
		if err := k.person(where, id, false); err != nil {
			return err
		}
	}
	for _, caste := range w.Caste {
		if !k.castes[caste] {
			return fmt.Errorf("%s: unknown caste %s", where, caste)
		}
	}
	if w.Item != nil {
		if w.Item.Owner != "hero" {
			if err := k.person(where, w.Item.Owner, s != nil && s.self); err != nil {
				return err
			}
		}
		if _, ok := k.c.Inventory.Definitions[w.Item.Item]; !ok {
			return fmt.Errorf("%s: unknown item %s", where, w.Item.Item)
		}
	}
	switch w.World {
	case "", "passage_open", "self_trades":
	default:
		return fmt.Errorf("%s: unknown world query %s", where, w.World)
	}
	for _, id := range []string{w.SeenBy, w.NotSeenBy} {
		if id != "" {
			if err := k.person(where, id, false); err != nil {
				return err
			}
		}
	}
	for i := range w.Any {
		if err := k.when(fmt.Sprintf("%s.any[%d]", where, i), &w.Any[i], s, reader); err != nil {
			return err
		}
	}
	if len(w.Any) == 1 {
		return fmt.Errorf("%s: any of one condition", where)
	}
	return k.when(where+".not", w.Not, s, reader)
}

func (k *memoryChecker) do(where string, list []Do, s *convScope, writer string, gates ...*When) error {
	for i, d := range list {
		at := fmt.Sprintf("%s.do[%d]", where, i)
		n := 0
		for _, set := range []bool{d.Fact != "", d.Topic != "", d.Learn != "", d.Trust != nil, d.GiveItem != nil, d.ItemCondition != nil, d.Quest != nil, d.Transfer != nil, d.RemovePlacement != "", d.PlacementCondition != nil, d.RevealNode != "", d.DeckRide != "", d.ResumeRoutine != "", d.RatingLoss > 0, d.Visor != ""} {
			if set {
				n++
			}
		}
		if n != 1 {
			return fmt.Errorf("%s: an effect does exactly one thing", at)
		}
		if len(d.Args) > 0 && d.Fact == "" {
			return fmt.Errorf("%s: arguments belong to a fact", at)
		}
		if err := k.when(at+".when", d.When, s, "условие: "+writer); err != nil {
			return err
		}
		if err := k.storyDo(at, d, i); err != nil {
			return err
		}
		self := s != nil && s.self
		switch {
		case d.Fact != "":
			if k.m.Facts[d.Fact] == nil {
				return fmt.Errorf("%s: unknown fact %s", at, d.Fact)
			}
			if err := k.factArgs(at, d.Fact, d.Args, true); err != nil {
				return err
			}
			k.links.add(k.links.factWriters, d.Fact, writer)
			k.writers = append(k.writers, memoryWriter{fact: d.Fact, where: at, gates: append(append([]*When(nil), gates...), d.When)})
			if s != nil {
				k.writers[len(k.writers)-1].conv = s.conv
				k.writers[len(k.writers)-1].node = s.node
			}
		case d.Visor != "":
			if d.Visor != "up" && d.Visor != "down" || k.c.Visor == nil {
				return fmt.Errorf("%s: visor is up or down, and the world needs a visor", at)
			}
		case d.Learn != "":
			if !self || k.m.Facts[d.Learn] == nil {
				return fmt.Errorf("%s: learn needs a conversation speaker and a declared fact", at)
			}
			k.read(true, d.Learn, "разговор "+writer)
		case d.Topic != "":
			if k.m.Topics[d.Topic] == nil {
				return fmt.Errorf("%s: unknown topic %s", at, d.Topic)
			}
			k.links.add(k.links.topicWriters, d.Topic, writer)
			k.writers = append(k.writers, memoryWriter{topic: d.Topic, where: at, gates: append(append([]*When(nil), gates...), d.When)})
			if s != nil {
				k.writers[len(k.writers)-1].conv = s.conv
				k.writers[len(k.writers)-1].node = s.node
			}
		case d.Trust != nil:
			if err := k.person(at, d.Trust.Who, self); err != nil {
				return err
			}
		case d.GiveItem != nil:
			if err := k.person(at, d.GiveItem.From, self); err != nil {
				return err
			}
			if _, ok := k.c.Inventory.Definitions[d.GiveItem.Item]; !ok {
				return fmt.Errorf("%s: unknown item %s", at, d.GiveItem.Item)
			}
		case d.ItemCondition != nil:
			if err := k.person(at, d.ItemCondition.Owner, self); err != nil {
				return err
			}
			if _, ok := k.c.Inventory.Definitions[d.ItemCondition.Item]; !ok {
				return fmt.Errorf("%s: unknown item %s", at, d.ItemCondition.Item)
			}
		}
	}
	return nil
}

func (k *memoryChecker) lines(where string, lines []ConvLine, speakers map[string]bool, s *convScope, reader string) error {
	for i, l := range lines {
		at := fmt.Sprintf("%s.lines[%d]", where, i)
		if l.Speaker == "self" {
			if s == nil || !s.self {
				return fmt.Errorf("%s: self speaks only in a conversation opened with a person", at)
			}
		} else if l.Speaker != "narrator" && !speakers[l.Speaker] {
			return fmt.Errorf("%s: %s does not take part in this conversation", at, l.Speaker)
		}
		for _, id := range l.Actors {
			if err := k.person(at, id, false); err != nil {
				return err
			}
		}
		if err := k.variants(at, l.Text, l.Variants, s, reader); err != nil {
			return err
		}
		if err := k.when(at+".when", l.When, s, reader); err != nil {
			return err
		}
	}
	return nil
}

func (k *memoryChecker) variants(where, text string, variants []ConvVariant, s *convScope, reader string) error {
	if err := k.text(where, text); err != nil {
		return err
	}
	for i, v := range variants {
		at := fmt.Sprintf("%s.variants[%d]", where, i)
		if err := k.text(at, v.Text); err != nil {
			return err
		}
		if err := k.when(at+".when", &v.When, s, reader); err != nil {
			return err
		}
	}
	return nil
}

func (k *memoryChecker) conversation(c *Conversation) error {
	where := "world.conversations." + c.ID
	if len(c.Entries) == 0 || len(c.Nodes) == 0 {
		return fmt.Errorf("%s: needs entries and nodes", where)
	}
	if c.Reach < 1 || c.LingerSeconds < 0 || c.LingerSeconds > 120 || c.AnswerSeconds < 0 || c.AnswerSeconds > 600 {
		return fmt.Errorf("%s: invalid reach, linger or answer time", where)
	}
	if c.AnswerSeconds > 0 && c.Events["timeout"] == nil {
		return fmt.Errorf("%s: a talk that waits for an answer needs its timeout event", where)
	}
	speakers := map[string]bool{}
	for _, id := range c.Speakers {
		if err := k.person(where, id, false); err != nil {
			return err
		}
		speakers[id] = true
	}
	for id, name := range c.NamedSpeakers {
		if !memoryWord.MatchString(id) {
			return fmt.Errorf("%s: invalid non-person speaker %q", where, id)
		}
		if err := k.text(where, name); err != nil {
			return err
		}
		speakers[id] = true
	}
	s := &convScope{conv: c, id: c.ID, options: map[string]bool{}, voices: map[string]bool{}, entries: map[string]bool{}, self: true}
	for _, e := range c.Entries {
		if s.entries[e.ID] {
			return fmt.Errorf("%s: repeated entry %s", where, e.ID)
		}
		s.entries[e.ID] = true
	}
	nodes := sortedKeys(c.Nodes)
	for _, id := range nodes {
		n := c.Nodes[id]
		if !memoryWord.MatchString(id) || len(n.Options) == 0 {
			return fmt.Errorf("%s.%s: a node needs answers", where, id)
		}
		for _, o := range n.Options {
			if s.options[o.ID] {
				return fmt.Errorf("%s: answer %s twice (answers are remembered by id per conversation)", where, o.ID)
			}
			s.options[o.ID] = true
		}
		for _, v := range n.Voices {
			if s.voices[v.ID] {
				return fmt.Errorf("%s: voice %s twice", where, v.ID)
			}
			s.voices[v.ID] = true
		}
	}
	reader := "разговор " + c.ID
	if c.Waits != "" {
		reader = "ждёт: " + reader
	}
	// entries: the first that holds; the last one without a condition is «usual», unless an event opens it in a window
	for i, e := range c.Entries {
		at := fmt.Sprintf("%s.entries.%s", where, e.ID)
		if c.Nodes[e.Node] == nil {
			return fmt.Errorf("%s: unknown node %s", at, e.Node)
		}
		if c.Nodes[e.Node].AfterDecision {
			return fmt.Errorf("%s: follow-up node %s requires a decision", at, e.Node)
		}
		if e.When == nil && i != len(c.Entries)-1 {
			return fmt.Errorf("%s: an entry without a condition must be the last (the ones after it are never taken)", at)
		}
		if err := k.when(at+".when", e.When, s, reader+" (вход "+e.ID+")"); err != nil {
			return err
		}
		if err := k.lines(at, e.Lines, speakers, s, reader); err != nil {
			return err
		}
		if err := k.do(at, e.Do, s, reader+": "+e.ID, e.When); err != nil {
			return err
		}
	}
	if last := c.Entries[len(c.Entries)-1]; !c.Event && last.When != nil {
		return fmt.Errorf("%s: no «usual» entry (the last without a condition); a conversation opened only in a window is event: true", where)
	}
	writer := func(what string) string { return reader + ": " + what }
	closes := map[string]bool{}
	for _, id := range nodes {
		s.node = id
		n := c.Nodes[id]
		at := where + "." + id
		_, stageHasHero := n.Stage["char.hero"]
		if n.KeepStage && (len(n.Stage) == 0 || stageHasHero) {
			return fmt.Errorf("%s: only NPC stage goals can be kept", at)
		}
		if len(n.Stage) > 0 {
			if c.StageLevel == "" {
				return fmt.Errorf("%s: stage movement needs a level", at)
			}
			for actor := range n.Stage {
				if err := k.person(at, actor, false); err != nil {
					return err
				}
			}
		}
		if err := k.lines(at, n.Lines, speakers, s, reader); err != nil {
			return err
		}
		if err := k.do(at, n.Do, s, writer("узел "+id)); err != nil {
			return err
		}
		for _, v := range n.Voices {
			vat := at + ".voice." + v.ID
			if k.c.DialogueRules == nil {
				return fmt.Errorf("%s: a voice needs world.dialogue_rules", vat)
			}
			if _, ok := k.c.DialogueRules.Skills[v.Skill]; !ok || v.AtLeast < 0 || v.AtLeast > 100 {
				return fmt.Errorf("%s: unknown skill %s or threshold %d", vat, v.Skill, v.AtLeast)
			}
			if err := k.variants(vat, v.Text, v.Variants, s, reader); err != nil {
				return err
			}
			if err := k.when(vat+".when", v.When, s, reader+" (голос "+v.ID+")"); err != nil {
				return err
			}
			if err := k.do(vat, v.Do, s, writer("голос "+v.ID), v.When); err != nil {
				return err
			}
		}
		if err := k.lines(at+".tail_lines", n.TailLines, speakers, s, reader); err != nil {
			return err
		}
		for _, o := range n.Options {
			oat := at + "." + o.ID
			if o.Continue && (o.Check != nil || o.Trade || o.Next == "" && o.Close == "") {
				return fmt.Errorf("%s: a continuation needs a next node or an ending", oat)
			}
			if !memoryWord.MatchString(o.ID) {
				return fmt.Errorf("%s: answer id", oat)
			}
			if err := k.variants(oat, o.Text, o.Variants, s, reader); err != nil {
				return err
			}
			if err := k.when(oat+".when", o.When, s, reader+" (ответ "+o.ID+")"); err != nil {
				return err
			}
			if err := k.lines(oat+".reply", o.Reply, speakers, s, reader); err != nil {
				return err
			}
			if err := k.do(oat, o.Do, s, writer("ответ "+o.ID), o.When); err != nil {
				return err
			}
			if o.Next != "" && c.Nodes[o.Next] == nil {
				return fmt.Errorf("%s: unknown node %s", oat, o.Next)
			}
			if o.Next != "" && c.Nodes[o.Next].AfterDecision != n.AfterDecision {
				return fmt.Errorf("%s: next cannot cross into or out of a follow-up", oat)
			}
			if o.FollowUp != "" {
				target := c.Nodes[o.FollowUp]
				if n.AfterDecision || target == nil || !target.AfterDecision || o.Close == "" {
					return fmt.Errorf("%s: follow_up needs a closing answer and an after_decision node", oat)
				}
			}
			if o.Trade && (o.Next != "" || o.Close != "" || o.Check != nil) {
				return fmt.Errorf("%s: a trade answer opens the trade window and nothing else", oat)
			}
			if o.Next != "" && o.Close != "" {
				return fmt.Errorf("%s: an answer goes on or closes, not both", oat)
			}
			if o.Close != "" {
				closes[o.Close] = true
			}
			if o.KeepUsedCheck && (o.Check == nil || o.Check.Kind != "once") {
				return fmt.Errorf("%s: keep_used_check needs a once check", oat)
			}
			if (o.Check == nil) != (o.Fail == nil) {
				return fmt.Errorf("%s: a skill check needs its failure, and only a check has one", oat)
			}
			if o.Check != nil {
				if err := k.c.DialogueRules.skillCheck(oat, *o.Check); err != nil {
					return err
				}
				// failure is content too (doc 103 §8а): its own lines and a consequence, never «the end with nothing»
				f := o.Fail
				if len(f.Reply) == 0 || len(f.Do) == 0 && f.Next == "" && f.Close == "" {
					return fmt.Errorf("%s: the failure of a check needs its lines and a consequence (an effect, a node or an outcome)", oat)
				}
				if f.Next != "" && c.Nodes[f.Next] == nil {
					return fmt.Errorf("%s.fail: unknown node %s", oat, f.Next)
				}
				if f.Next != "" && c.Nodes[f.Next].AfterDecision != n.AfterDecision {
					return fmt.Errorf("%s.fail: next cannot cross into or out of a follow-up", oat)
				}
				if f.Next != "" && f.Close != "" {
					return fmt.Errorf("%s.fail: goes on or closes, not both", oat)
				}
				// A retry may close on success and explicitly return to the
				// same node on failure, keeping its other authored paths.
				retryHere := o.Check.Kind == "retry" && o.Close != "" && f.Next == id
				if (o.Close == "") != (f.Close == "") && !retryHere {
					return fmt.Errorf("%s: a closing answer closes on failure too", oat)
				}
				if f.Close != "" {
					closes[f.Close] = true
				}
				if err := k.lines(oat+".fail.reply", f.Reply, speakers, s, reader); err != nil {
					return err
				}
				if err := k.do(oat+".fail", f.Do, s, writer("провал "+o.ID), o.When); err != nil {
					return err
				}
			}
		}
	}
	s.node = ""
	for _, id := range sortedKeys(c.Events) {
		e := c.Events[id]
		at := where + ".events." + id
		if !memoryWord.MatchString(e.Close) {
			return fmt.Errorf("%s: an event closes with a word", at)
		}
		closes[e.Close] = true
		if err := k.lines(at, e.Lines, speakers, s, reader); err != nil {
			return err
		}
		if err := k.do(at, e.Do, s, writer("событие "+id)); err != nil {
			return err
		}
	}
	// every node is reached from an entry, and from every node a closing answer is reachable (no dead end)
	reached := map[string]bool{}
	queue := []string{}
	for _, e := range c.Entries {
		if !reached[e.Node] {
			reached[e.Node] = true
			queue = append(queue, e.Node)
		}
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, o := range c.Nodes[id].Options {
			for _, next := range []string{o.Next, o.FollowUp, failNext(o)} {
				if next != "" && !reached[next] {
					reached[next] = true
					queue = append(queue, next)
				}
			}
		}
	}
	exits := map[string]bool{}
	for changed := true; changed; {
		changed = false
		for _, id := range nodes {
			if exits[id] {
				continue
			}
			for _, o := range c.Nodes[id].Options {
				if o.Close != "" && o.FollowUp == "" || o.Next != "" && exits[o.Next] || o.FollowUp != "" && exits[o.FollowUp] {
					exits[id], changed = true, true
					break
				}
			}
		}
	}
	for _, id := range nodes {
		if !reached[id] {
			return fmt.Errorf("%s.%s: no entry or answer leads to this node", where, id)
		}
		if !exits[id] {
			return fmt.Errorf("%s.%s: no way out of this node (no closing answer is reachable)", where, id)
		}
	}
	// at most nine answers on screen (the keys 1–9, owner 21.11): no two answers whose conditions can hold together
	// make more than nine, an answer that replaces another counting once
	for _, id := range nodes {
		n := c.Nodes[id]
		names := map[string]bool{}
		for _, o := range n.Options {
			names[o.ID] = true
		}
		for _, o := range n.Options {
			if o.Replaces != "" && (!names[o.Replaces] || o.Replaces == o.ID) {
				return fmt.Errorf("%s.%s.%s: replaces %q, no other answer of this node", where, id, o.ID, o.Replaces)
			}
		}
		if most, together := maxAnswersShown(n.Options); most > 9 {
			return fmt.Errorf("%s.%s: up to %d answers on screen at once (%s); the keys reach 9 — fold one, or let a fact's answer replace the general one", where, id, most, strings.Join(together, ", "))
		}
	}
	k.links.closes[c.ID] = sortedKeys(closes)
	return nil
}

// literals: what an answer's condition requires at its top level — a fact or topic there or not, the entry, the
// speaker or caste. Two answers whose requirements contradict are never on screen together.
func answerLiterals(w *When) map[string]string {
	out := map[string]string{}
	if w == nil {
		return out
	}
	if w.Fact != nil {
		out["fact:"+w.Fact.ID] = "yes"
	}
	if w.NotFact != "" {
		out["fact:"+w.NotFact] = "no"
	}
	if w.Topic != "" {
		out["topic:"+w.Topic] = "yes"
	}
	if w.NotTopic != "" {
		out["topic:"+w.NotTopic] = "no"
	}
	if w.Entry != "" {
		out["entry"] = w.Entry
	}
	if len(w.Speaker) == 1 {
		out["speaker"] = w.Speaker[0]
	}
	if len(w.Caste) == 1 {
		out["caste"] = w.Caste[0]
	}
	return out
}

// maxAnswersShown: the largest set of a node's answers that can be on screen together (brute force over the node's
// answers, a node holds few).
func maxAnswersShown(options []ConvOption) (int, []string) {
	n := len(options)
	if n > 20 {
		return n, nil
	}
	lits := make([]map[string]string, n)
	for i := range options {
		lits[i] = answerLiterals(options[i].When)
	}
	apart := func(a, b int) bool {
		if options[a].Replaces == options[b].ID || options[b].Replaces == options[a].ID {
			return true
		}
		for key, v := range lits[a] {
			if w, ok := lits[b][key]; ok && w != v {
				return true
			}
		}
		return false
	}
	best, bestSet := 0, 0
	for set := 1; set < 1<<n; set++ {
		size := 0
		ok := true
		for a := 0; a < n && ok; a++ {
			if set&(1<<a) == 0 {
				continue
			}
			size++
			for b := a + 1; b < n; b++ {
				if set&(1<<b) != 0 && apart(a, b) {
					ok = false
					break
				}
			}
		}
		if ok && size > best {
			best, bestSet = size, set
		}
	}
	names := []string{}
	for a := 0; a < n; a++ {
		if bestSet&(1<<a) != 0 {
			names = append(names, options[a].ID)
		}
	}
	return best, names
}

func failNext(o ConvOption) string {
	if o.Fail == nil {
		return ""
	}
	return o.Fail.Next
}

// checkMemory: every fact, topic, person, item, skill, answer, node, voice and entry a condition or an effect names exists;
// every fact and topic is written somewhere and read somewhere (an outside writer or reader is marked with its reason);
// every conversation has an owner that opens it (or waits for its place), a «usual» entry unless it is an event, a way
// out of every node and content in every failure; every text is localized. It runs after the barks are compiled (castes,
// bark lines) and fills the links page.
func checkMemory(c *Compiled) error {
	m := c.Memory
	if m == nil {
		return nil
	}
	var life struct {
		Locations map[string]struct{ Terrain []string }
		Actors    []struct {
			ID string `json:"id"`
		} `json:"actors"`
	}
	if err := json.Unmarshal(c.Life, &life); err != nil {
		return err
	}
	k := &memoryChecker{c: c, m: m, persons: map[string]bool{}, castes: map[string]bool{}, messages: map[string]bool{},
		links: &memoryLinks{factWriters: map[string][]string{}, factReaders: map[string][]string{}, topicWriters: map[string][]string{},
			topicReaders: map[string][]string{}, factSeen: map[string]bool{}, topicSeen: map[string]bool{}, factScripts: map[string][]string{}, topicScripts: map[string][]string{}, opened: map[string]string{}, closes: map[string][]string{}, people: map[string][]string{}}}
	for _, a := range life.Actors {
		k.persons[a.ID] = true
	}
	if c.Barks != nil {
		for _, caste := range c.Barks.Castes {
			k.castes[caste] = true
		}
	}
	names := map[string]bool{}
	for _, msg := range c.Localization.Messages {
		k.messages[msg.Key] = true
		if strings.HasPrefix(msg.Key, "actor.") && strings.HasSuffix(msg.Key, ".name") {
			names[msg.Key] = strings.TrimSpace(msg.Texts["ru"]) != "" && strings.TrimSpace(msg.Texts["en"]) != ""
		}
	}
	talkName := func(where, person string) error {
		key := "actor." + person + ".name"
		if !names[key] {
			return fmt.Errorf("%s: the name of %s needs ru and en for %q", where, person, key)
		}
		return nil
	}
	if m.InterjectionRules.FreshDays < 1 || m.InterjectionRules.HeardBelief <= 0 || m.InterjectionRules.HeardBelief >= 1 {
		return fmt.Errorf("world.memory.interjection_rules: fresh days and the heard belief")
	}
	if err := k.checkStoryJournal(); err != nil {
		return err
	}
	// facts: the visibility and who knows at once agree; texts localized; outside writers and readers count
	for _, id := range sortedKeys(m.Facts) {
		f := m.Facts[id]
		where := "world.memory.facts." + id
		witnesses := f.SightCells > 0 || f.HearingCells > 0
		switch f.Visibility {
		case "private":
			if witnesses || f.Recorded || f.Rumour {
				return fmt.Errorf("%s: a private fact has no witnesses, record or rumour", where)
			}
		case "witnessed":
			if !witnesses && len(f.KnownBy) == 0 {
				return fmt.Errorf("%s: a witnessed fact needs who sees or hears it", where)
			}
		case "recorded":
			if !f.Recorded {
				return fmt.Errorf("%s: a recorded fact is in the record", where)
			}
		case "public":
		default:
			return fmt.Errorf("%s: unknown visibility %s", where, f.Visibility)
		}
		if f.MemoryDays < 1 {
			return fmt.Errorf("%s: memory days", where)
		}
		for name, values := range f.Args {
			if !memoryWord.MatchString(name) || len(values) == 0 {
				return fmt.Errorf("%s: argument %s", where, name)
			}
		}
		for _, who := range f.KnownBy {
			if err := k.person(where, who, true); err != nil {
				return err
			}
		}
		for _, key := range []string{f.Journal, f.Mention} {
			if key != "" {
				if err := k.text(where, key); err != nil {
					return err
				}
			}
		}
		if f.Journal != "" {
			k.read(true, id, "журнал "+f.Journal)
		}
		for _, w := range f.ExternalWriters {
			k.links.add(k.links.factWriters, id, "вне: "+w)
		}
		for _, r := range f.ExternalReaders {
			if err := k.externalReader(where, id, r, true); err != nil {
				return err
			}
		}
		if f.OnTrade != nil {
			if err := k.person(where, f.OnTrade.Seller, false); err != nil {
				return err
			}
			if err := k.factArgs(where+".on_trade", id, f.OnTrade.Args, true); err != nil {
				return err
			}
			k.links.add(k.links.factWriters, id, "покупка у "+f.OnTrade.Seller)
		}
	}
	for _, id := range sortedKeys(m.Topics) {
		t := m.Topics[id]
		where := "world.memory.topics." + id
		if t.Journal != "" {
			if err := k.text(where, t.Journal); err != nil {
				return err
			}
			k.read(false, id, "журнал "+t.Journal)
		}
		for _, line := range t.FromBarks {
			if c.Barks == nil {
				return fmt.Errorf("%s: heard barks need the barks catalog", where)
			}
			if _, _, ok := c.Barks.Line(line); !ok {
				return fmt.Errorf("%s: unknown bark line %s", where, line)
			}
			k.links.add(k.links.topicWriters, id, "услышанный барк "+line)
		}
		if t.HearingCells < 1 {
			return fmt.Errorf("%s: hearing cells", where)
		}
		for _, w := range t.ExternalWriters {
			k.links.add(k.links.topicWriters, id, "вне: "+w)
		}
		for _, r := range t.ExternalReaders {
			if err := k.externalReader(where, id, r, false); err != nil {
				return err
			}
		}
	}
	for _, level := range sortedKeys(m.AutoTalks) {
		for _, event := range m.AutoTalks[level] {
			where := "world.memory.auto_talks." + level
			conv := c.Conversations[event.Conversation]
			if _, ok := life.Locations[level]; !ok || conv == nil || !conv.Event ||
				conv.StageLevel != level || event.When == nil || event.When.HeroAt == nil ||
				event.When.HeroAt.Level != level || !k.persons[event.Speaker] {
				return fmt.Errorf("%s: need a same-level event, speaker and hero approach", where)
			}
			if err := k.when(where, event.When, nil, "вход по месту "+event.Conversation); err != nil {
				return err
			}
			k.links.opened[event.Conversation] = "Подход к месту при выполненных условиях"
		}
	}
	if len(m.Arrivals) > 0 {
		var travel struct{ Edges []struct{ ID, To string } }
		if err := json.Unmarshal(c.Life, &travel); err != nil {
			return err
		}
		for _, id := range sortedKeys(m.Arrivals) {
			a := m.Arrivals[id]
			where := "world.memory.arrivals." + id
			if !slices.ContainsFunc(travel.Edges, func(e struct{ ID, To string }) bool { return e.ID == id }) {
				return fmt.Errorf("%s: unknown Life edge", where)
			}
			if err := k.when(where, a.When, nil, where); err != nil {
				return err
			}
			if err := k.do(where, a.Do, nil, where, a.When); err != nil {
				return err
			}
		}
	}
	// who opens which conversation
	talkOf := map[string]string{}
	others := ""
	for i, t := range m.Talks {
		where := fmt.Sprintf("world.memory.talks[%d]", i)
		if err := k.when(where+".when", t.When, nil, "условие: "+t.Conversation); err != nil {
			return err
		}
		if t.Others {
			if others != "" {
				return fmt.Errorf("%s: %s already takes everyone else", where, others)
			}
			if t.Open != "always" {
				return fmt.Errorf("%s: the talk of everyone else opens always", where)
			}
			others = t.Conversation
		}
		conv := c.Conversations[t.Conversation]
		if conv == nil || conv.Event || conv.Waits != "" {
			return fmt.Errorf("%s: unknown, event or waiting conversation %s", where, t.Conversation)
		}
		if t.Open != "news" && t.Open != "always" {
			return fmt.Errorf("%s: open is news or always", where)
		}
		for _, p := range t.People {
			if err := k.person(where, p, false); err != nil {
				return err
			}
			if talkOf[p] != "" {
				return fmt.Errorf("%s: %s already talks in %s", where, p, talkOf[p])
			}
			// the column shows the speaker's name: a person who talks has one in the texts
			if err := talkName(where, p); err != nil {
				return err
			}
			talkOf[p] = t.Conversation
			k.links.add(k.links.people, p, t.Conversation)
		}
		k.links.opened[t.Conversation] = "«Поговорить» с человеком, когда ему есть что сказать (" + t.Open + ")"
		if t.Others {
			k.links.opened[t.Conversation] = "«Поговорить» с любым человеком (" + t.Open + "); у кого нет своих слов — общий разговор"
		}
	}
	// trade inside a talk: its rows and texts
	trades := false
	for _, conv := range c.Conversations {
		for _, n := range conv.Nodes {
			for _, o := range n.Options {
				trades = trades || o.Trade
			}
		}
	}
	if trades {
		tr := m.Trade
		if tr.Rows < 5 || tr.Rows > 9 {
			return fmt.Errorf("world.memory.trade.rows: %d (5–9 numbered rows)", tr.Rows)
		}
		for name, key := range map[string]string{"more": tr.More, "prev": tr.Prev, "done": tr.Done, "sell": tr.Sell, "buy": tr.Buy, "balance": tr.Balance,
			"cash": tr.Cash, "load": tr.Load, "count": tr.Count, "mass": tr.Mass, "bought": tr.Bought, "short": tr.Short, "gone": tr.Gone,
			"failed": tr.Failed, "closed": tr.Closed, "away": tr.Away, "empty": tr.Empty, "nothing": tr.Nothing} {
			if err := k.text("world.memory.trade."+name, key); err != nil {
				return err
			}
		}
	}
	if others != "" {
		for _, a := range life.Actors {
			if a.ID == "char.hero" || talkOf[a.ID] != "" {
				continue
			}
			if err := talkName("world.memory.talks: "+others, a.ID); err != nil {
				return err
			}
		}
	}
	if e := c.CalendarEncounter; e != nil {
		for _, person := range []string{e.Actor, e.Guard} {
			if err := talkName("calendar encounter", person); err != nil {
				return err
			}
		}
		for _, slot := range []struct{ id, what string }{
			{e.Talk.Sack, "встреча: у мешка, дни 1–" + fmt.Sprint(e.FirstDays)},
			{e.Talk.Custody, "встреча: арест, день " + fmt.Sprint(e.FirstDays+e.MissingDays+1)},
			{e.Talk.Gate, "встреча: у ворот после побега"},
		} {
			if c.Conversations[slot.id] == nil {
				return fmt.Errorf("calendar encounter: unknown conversation %s", slot.id)
			}
			k.links.opened[slot.id] = slot.what
			k.links.add(k.links.people, e.Actor, slot.id)
		}
		for _, f := range []struct{ id, what string }{{e.Facts.Missing, "встреча: дни пропажи"}, {e.Facts.Fight, "встреча: бой с охранником во время ареста"}} {
			if m.Facts[f.id] == nil {
				return fmt.Errorf("calendar encounter: unknown fact %s", f.id)
			}
			k.links.add(k.links.factWriters, f.id, f.what)
		}
	}
	if start := c.Start; start != nil {
		d := c.Conversations[start.Conversation]
		l, ok := life.Locations[start.Level]
		if d == nil || !d.Event || !ok || !k.persons[start.Speaker] {
			return fmt.Errorf("world.start: needs an event, level and Life speaker")
		}
		walks := func(at storyCell) bool {
			return at.Y >= 0 && at.Y < len(l.Terrain) && at.X >= 0 && at.X < len(l.Terrain[at.Y]) &&
				c.Walkable[string(l.Terrain[at.Y][at.X])]
		}
		if !walks(start.At) {
			return fmt.Errorf("world.start: invalid starting cell %+v", start.At)
		}
		marks := map[storyCell]bool{}
		for _, at := range start.Marks {
			if !walks(at) || marks[at] {
				return fmt.Errorf("world.start: invalid or repeated stage mark %+v", at)
			}
			marks[at] = true
		}
		if d.StageLevel != "" && d.StageLevel != start.Level {
			return fmt.Errorf("world.start: stage level differs from the opening level")
		}
		if m.Facts[start.StatusFact] == nil || m.Facts[start.AbilityFact] == nil {
			return fmt.Errorf("world.start: unknown status or ability fact")
		}
		switch start.Mode {
		case "story":
		case "test_bridge":
			found := false
			if c.PaintedPieces != nil {
				_, found = c.PaintedPieces.Level(start.TestLevel)
			}
			// the test level is a painted-pieces level of the Life world, or a frozen (authored) level of the level builder,
			// which exists only in its own derived world and so is no Life location of the canonical one
			if !found {
				if c.LevelBuilder != nil {
					if d, ok := c.LevelBuilder.Level(start.TestLevel); ok && d.Frozen != nil {
						break
					}
				}
				detail := "no level builder catalog"
				if c.LevelBuilder != nil {
					d, ok := c.LevelBuilder.Level(start.TestLevel)
					detail = fmt.Sprintf("the builder has %d levels, the level is there: %v, it is frozen: %v", len(c.LevelBuilder.Levels), ok, d.Frozen != nil)
				}
				return fmt.Errorf("world.start: test_level %q is no painted-pieces level or frozen builder level (%s)", start.TestLevel, detail)
			}
			if _, ok := life.Locations[start.TestLevel]; !ok {
				return fmt.Errorf("world.start: test_level %q is no painted-pieces level of the Life world", start.TestLevel)
			}
		default:
			return fmt.Errorf("world.start: unknown mode %q", start.Mode)
		}
		seenUse := map[string]bool{}
		for _, touch := range c.TestTouch {
			if seenUse[touch.Use] {
				return fmt.Errorf("world.test_touch names use %q twice", touch.Use)
			}
			seenUse[touch.Use] = true
			if touch.Exit == nil {
				continue
			}
			if _, ok := life.Locations[touch.Exit.Level]; !ok {
				return fmt.Errorf("world.test_touch exit %q leads to %q, no location of the Life world", touch.Use, touch.Exit.Level)
			}
			if touch.Exit.Scenario != "life" && touch.Exit.Scenario != "life100" && touch.Exit.Scenario != "life300" {
				return fmt.Errorf("world.test_touch exit %q leads to unknown scenario %q", touch.Use, touch.Exit.Scenario)
			}
		}
		for _, actor := range sortedKeys(start.Promotions) {
			promotion := start.Promotions[actor]
			if !k.persons[actor] || !k.castes[promotion.Status] || m.Facts[promotion.Fact] == nil {
				return fmt.Errorf("world.start: invalid promotion for %s", actor)
			}
			k.read(true, promotion.Fact, "допуск к зонам")
		}
		k.links.opened[start.Conversation] = "Вход в новую игру"
		for _, fact := range []string{start.StatusFact, start.AbilityFact} {
			k.read(true, fact, "интерфейс чипа")
		}
	}
	for _, id := range sortedKeys(c.Conversations) {
		conv := c.Conversations[id]
		if conv.ID != id {
			return fmt.Errorf("world.conversations.%s: id %s", id, conv.ID)
		}
		if conv.Waits != "" {
			if k.links.opened[id] != "" {
				return fmt.Errorf("world.conversations.%s: waits for its place, yet something opens it", id)
			}
			k.links.opened[id] = "ждёт места: " + conv.Waits
		}
		if k.links.opened[id] == "" {
			return fmt.Errorf("world.conversations.%s: nobody opens it (a talk, the encounter, or waits with its reason)", id)
		}
		if err := k.conversation(conv); err != nil {
			return err
		}
		if conv.StageLevel != "" {
			location, ok := life.Locations[conv.StageLevel]
			if !ok {
				return fmt.Errorf("world.conversations.%s: unknown stage level %s", id, conv.StageLevel)
			}
			for _, node := range sortedKeys(conv.Nodes) {
				stage := conv.Nodes[node].Stage
				for _, actor := range sortedKeys(stage) {
					at := stage[actor]
					if at.Y < 0 || at.Y >= len(location.Terrain) || at.X < 0 || at.X >= len(location.Terrain[at.Y]) ||
						!c.Walkable[string(location.Terrain[at.Y][at.X])] {
						return fmt.Errorf("world.conversations.%s.%s: cannot stage %s at %+v", id, node, actor, at)
					}
				}
			}
		}
	}
	// interjections: one per person, fact and belief; spoken where the person talks, or waiting for that place
	seen := map[string]bool{}
	for i, in := range m.Interjections {
		where := fmt.Sprintf("world.memory.interjections[%d] %s", i, in.ID)
		if m.Facts[in.Fact] == nil {
			return fmt.Errorf("%s: unknown fact %s", where, in.Fact)
		}
		if err := k.person(where, in.Speaker, false); err != nil {
			return err
		}
		if err := k.text(where, in.Text); err != nil {
			return err
		}
		if in.Belief != "witness" && in.Belief != "heard" {
			return fmt.Errorf("%s: belief", where)
		}
		key := in.Speaker + "|" + in.Fact + "|" + in.Belief
		if seen[key] || seen["id|"+in.ID] {
			return fmt.Errorf("%s: a second interjection of %s about %s", where, in.Speaker, in.Fact)
		}
		seen[key], seen["id|"+in.ID] = true, true
		if talkOf[in.Speaker] == "" && in.Waits == "" {
			return fmt.Errorf("%s: %s talks nowhere (add him to a talk, or say where it waits)", where, in.Speaker)
		}
		if talkOf[in.Speaker] != "" && in.Waits != "" {
			return fmt.Errorf("%s: waits, yet %s already talks in %s", where, in.Speaker, talkOf[in.Speaker])
		}
		reader := "вставка " + in.ID
		switch {
		case in.Waits != "":
			reader = "ждёт: " + reader
		case in.Belief == "heard" && m.Journal == nil:
			reader = "слух, шаг 2: " + reader
		case in.Belief == "heard" && !m.Facts[in.Fact].Rumour:
			return fmt.Errorf("%s: heard interjection needs a fact that travels as a rumour", where)
		}
		k.read(true, in.Fact, reader)
		if err := k.when(where+".when", in.When, nil, reader); err != nil {
			return err
		}
		if err := k.do(where, in.Do, nil, reader, in.When, &When{Fact: &FactWhen{ID: in.Fact}}); err != nil {
			return err
		}
		if v := in.Voice; v != nil {
			if c.DialogueRules == nil {
				return fmt.Errorf("%s: a voice needs world.dialogue_rules", where)
			}
			if _, ok := c.DialogueRules.Skills[v.Skill]; !ok {
				return fmt.Errorf("%s: unknown skill %s", where, v.Skill)
			}
			if err := k.text(where+".voice", v.Text); err != nil {
				return err
			}
			if err := k.when(where+".voice.when", v.When, nil, reader+" (голос)"); err != nil {
				return err
			}
		}
	}
	if err := k.checkStoryRules(life.Locations); err != nil {
		return err
	}
	if acts := c.StoryActs; acts != nil {
		for _, id := range sortedKeys(acts.Quests) {
			f := acts.Quests[id].Fate
			if f.Mode == "expire" || f.Mode == "fail" {
				k.links.add(k.links.factWriters, f.Fact, "встреча: смена акта "+f.At)
			}
		}
	}
	if err := k.checkWriters(); err != nil {
		return err
	}
	// No dead branch: every fact and topic has a writer and a visible reader.
	var dead []error
	for _, id := range sortedKeys(m.Facts) {
		if len(k.links.factWriters[id]) == 0 {
			dead = append(dead, fmt.Errorf("world.memory.facts.%s: nothing writes it (a dead branch for every condition on it)", id))
		}
		if !k.links.factSeen[id] && len(k.links.factScripts[id]) == 0 {
			dead = append(dead, fmt.Errorf("world.memory.facts.%s: nothing reads it (a fact nobody remembers is a flag)", id))
		}
	}
	for _, id := range sortedKeys(m.Topics) {
		if len(k.links.topicWriters[id]) == 0 {
			dead = append(dead, fmt.Errorf("world.memory.topics.%s: nothing gives it to the hero", id))
		}
		if !k.links.topicSeen[id] && len(k.links.topicScripts[id]) == 0 {
			dead = append(dead, fmt.Errorf("world.memory.topics.%s: nothing reads it", id))
		}
	}
	if len(dead) > 0 {
		return errors.Join(dead...)
	}
	c.memoryLinks = k.links
	c.linksPage = memoryLinksPage(c, k.links)
	return nil
}

// memoryLinksPage: the map of links (doc 103 §6) — conversations ↔ facts ↔ topics ↔ people, who writes and who reads, and
// what hangs (data waiting for its place, readers outside the world yet).
func memoryLinksPage(c *Compiled, l *memoryLinks) []byte {
	m := c.Memory
	esc := html.EscapeString
	var b strings.Builder
	list := func(items []string) string {
		if len(items) == 0 {
			return `<span class="gap">—</span>`
		}
		out := make([]string, 0, len(items))
		for _, it := range items {
			class := ""
			if strings.HasPrefix(it, "вне: ") || strings.HasPrefix(it, "ждёт") || strings.HasPrefix(it, "слух") {
				class = ` class="out"`
			}
			out = append(out, "<li"+class+">"+esc(it)+"</li>")
		}
		return "<ul>" + strings.Join(out, "") + "</ul>"
	}
	b.WriteString(`<!doctype html>
<html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Карта связей разговоров</title>
<style>
:root{--bg:#f6f3ee;--ink:#22201c;--muted:#6f6a60;--line:#d9d2c5;--out:#8a5a1c;--head:#ece6db}
@media (prefers-color-scheme: dark){:root{--bg:#1b1a18;--ink:#e9e4da;--muted:#a49d90;--line:#3a362f;--out:#e0a85c;--head:#26241f}}
body{margin:0;background:var(--bg);color:var(--ink);font:15px/1.45 system-ui,sans-serif}
main{max-width:1180px;margin:0 auto;padding:24px 16px 64px}
h1{font-size:24px;margin:0 0 4px}h2{font-size:18px;margin:32px 0 8px}
p{color:var(--muted);margin:0 0 12px}
.wrap{overflow-x:auto}
table{border-collapse:collapse;width:100%;min-width:640px}
th,td{border-bottom:1px solid var(--line);padding:6px 8px;text-align:left;vertical-align:top}
th{background:var(--head);font-weight:600}
code{font:13px ui-monospace,monospace}
ul{margin:0;padding-left:16px}.out{color:var(--out)}.gap{color:var(--muted)}
</style></head><body><main>
<h1>Карта связей разговоров</h1>
<p>Сгенерировано ANG из CUE (док. 103 §6). Факты и темы — кто пишет и кто читает; разговоры — кто открывает и чем
кончаются; люди — где говорят. Оранжевым — то, что ждёт своего места, читается вне мира или ждёт слухов (шаг 2).</p>
`)
	b.WriteString(`<h2>Факты</h2><div class="wrap"><table><tr><th>факт</th><th>видимость</th><th>пишет</th><th>читает</th></tr>`)
	for _, id := range sortedKeys(m.Facts) {
		f := m.Facts[id]
		vis := f.Visibility
		if f.Recorded && vis != "recorded" {
			vis += " + recorded"
		}

		readers := list(l.factReaders[id])
		if !l.factSeen[id] && len(l.factScripts[id]) > 0 {
			readers = `<span class="out">читается только в сценарии</span>` + readers
		}
		fmt.Fprintf(&b, "<tr><td><code>%s</code></td><td>%s, %d дн.</td><td>%s</td><td>%s</td></tr>", esc(id), esc(vis), f.MemoryDays, list(l.factWriters[id]), readers)
	}
	b.WriteString(`</table></div><h2>Темы героя</h2><div class="wrap"><table><tr><th>тема</th><th>даёт</th><th>читает</th></tr>`)
	for _, id := range sortedKeys(m.Topics) {

		readers := list(l.topicReaders[id])
		if !l.topicSeen[id] && len(l.topicScripts[id]) > 0 {
			readers = `<span class="out">читается только в сценарии</span>` + readers
		}
		fmt.Fprintf(&b, "<tr><td><code>%s</code></td><td>%s</td><td>%s</td></tr>", esc(id), list(l.topicWriters[id]), readers)
	}
	b.WriteString(`</table></div><h2>Разговоры</h2><div class="wrap"><table><tr><th>разговор</th><th>открывает</th><th>входы</th><th>итоги</th></tr>`)
	for _, id := range sortedKeys(c.Conversations) {
		conv := c.Conversations[id]
		entries := []string{}
		for _, e := range conv.Entries {
			entries = append(entries, e.ID)
		}
		opened := l.opened[id]
		fmt.Fprintf(&b, "<tr><td><code>%s</code>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>", esc(id), map[bool]string{true: " · событие", false: ""}[conv.Event], list([]string{opened}), esc(strings.Join(entries, ", ")), esc(strings.Join(l.closes[id], ", ")))
	}
	b.WriteString(`</table></div><h2>Люди</h2><div class="wrap"><table><tr><th>человек</th><th>разговоры</th><th>вставки</th></tr>`)
	byPerson := map[string][]string{}
	for _, in := range m.Interjections {
		label := in.Fact
		if in.Belief == "heard" {
			label += " (слух, шаг 2)"
		}
		if in.Waits != "" {
			label = "ждёт: " + label
		}
		byPerson[in.Speaker] = append(byPerson[in.Speaker], label)
	}
	people := map[string]bool{}
	for p := range l.people {
		people[p] = true
	}
	for p := range byPerson {
		people[p] = true
	}
	for _, p := range sortedKeys(people) {
		fmt.Fprintf(&b, "<tr><td><code>%s</code></td><td>%s</td><td>%s</td></tr>", esc(p), list(l.people[p]), list(byPerson[p]))
	}
	b.WriteString("</table></div></main></body></html>\n")
	return []byte(b.String())
}
