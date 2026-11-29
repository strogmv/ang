package levelbuilder

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// All placement coordinates are integer millimetres. Navigation uses the same
// 500 mm cells as the ordinary Life/DeckVolume kernel.
type BuilderPoint struct {
	X int `json:"x"`
	Y int `json:"y"`
	Z int `json:"z"`
}
type BuilderBox struct {
	Min BuilderPoint `json:"min"`
	Max BuilderPoint `json:"max"`
}
type BuilderPort struct {
	ID        string       `json:"id"`
	Kind      string       `json:"kind"`
	Side      string       `json:"side"`
	At        BuilderPoint `json:"at"`
	Width     int          `json:"width_mm"`
	Height    int          `json:"height_mm"`
	Direction string       `json:"direction"`
	Network   string       `json:"network,omitempty"`
	Capacity  int          `json:"capacity_w,omitempty"`
	Load      int          `json:"load_w,omitempty"`
}
type BuilderSurface struct {
	ID             string    `json:"id"`
	Rect           PieceRect `json:"rect"`
	Height         int       `json:"height_mm"`
	Floor          string    `json:"floor"`
	Walkable       bool      `json:"walkable"`
	Boundary       string    `json:"boundary"`
	MaxAperture    int       `json:"max_aperture_mm"`
	BoundaryHeight int       `json:"boundary_height_mm"`
	BoundaryOffset int       `json:"boundary_offset_mm"`
}
type BuilderBody struct {
	ID       string     `json:"id"`
	Block    string     `json:"block"`
	Kind     string     `json:"kind"`
	Box      BuilderBox `json:"box"`
	Solid    bool       `json:"solid"`
	Support  string     `json:"support,omitempty"`
	Material string     `json:"material"`
	State    string     `json:"state,omitempty"`
}
type BuilderModel struct {
	ID       string       `json:"id"`
	Block    string       `json:"block"`
	Asset    string       `json:"asset"`
	At       BuilderPoint `json:"at"`
	Rotation int          `json:"rotation"`
	Support  string       `json:"support"`
	// SupportAlso: the bodies the rest of the base lies on in plan, besides Support (a collar on the shaft's housings)
	SupportAlso  []string             `json:"support_also,omitempty"`
	State        string               `json:"state,omitempty"`
	Paint        int                  `json:"paint"`
	JointOffsets []BuilderJointOffset `json:"joint_offsets,omitempty"`
	HiddenJoints []string             `json:"hidden_joints,omitempty"`
	Mount        string               `json:"mount,omitempty"`
	SupportAt    BuilderPoint         `json:"support_at_mm"`
	// Volumes "derived": the server's blocking cells of this ready model are
	// taken from its drawn triangles at expansion, never authored by hand.
	Volumes string `json:"volumes,omitempty"`
}
type BuilderJointOffset struct {
	Joint  string       `json:"joint"`
	Offset BuilderPoint `json:"offset_mm"`
}
type BuilderUse struct {
	ID       string       `json:"id"`
	Block    string       `json:"block"`
	Role     string       `json:"role"`
	At       BuilderPoint `json:"at"`
	Approach BuilderPoint `json:"approach"`
	Requires string       `json:"requires,omitempty"`
	Gives    string       `json:"gives,omitempty"`
	NameKey  string       `json:"name_key"`
	Target   string       `json:"target,omitempty"`
}
type BuilderVariant struct {
	ID       string            `json:"id"`
	Size     BuilderPoint      `json:"size"`
	Ports    []BuilderPort     `json:"ports"`
	Surfaces []BuilderSurface  `json:"surfaces"`
	Bodies   []BuilderBody     `json:"bodies"`
	Models   []BuilderModel    `json:"models"`
	Uses     []BuilderUse      `json:"uses"`
	Reserves []BuilderBody     `json:"reserves"`
	Cargo    []BuilderCargo    `json:"cargo"`
	Vertical []BuilderVertical `json:"vertical"`
	// People is how many are expected at once in the place (the crowd rule gives it vending machines); Mounts are the wall
	// places the machines may take.
	People int            `json:"people,omitempty"`
	Mounts []BuilderMount `json:"mounts,omitempty"`
}

// BuilderMount is a place on a wall where a system vending machine may stand (the crowd rule picks among them): the
// middle of the cabinet's back on the wall face, the way its front looks (0 = +X, 90 = +Y, 180 = -X, 270 = -Y), the wall
// body it is fixed to, the power port of the block that feeds it, and the run that brings the power from the block's input
// box to the machine.
type BuilderMount struct {
	ID     string       `json:"id"`
	At     BuilderPoint `json:"at"`
	Facing int          `json:"facing"`
	Wall   string       `json:"wall"`
	Power  string       `json:"power"`
	// Mode: "free" (free-standing, access from two sides, power by a visible run: floor channel, overhead tray or column),
	// "wall" (against a wall, one-sided, a visible run along the wall, opens forward), "built_in" (engineered: in a wall
	// cavity of the wall block, power and data through the hidden cavity, service by the Access panel or back corridor).
	Mode string `json:"mode"`
	// Source is the block's power input box (a body of kind power_input: the visible end of the block's cable port) the run
	// starts at; Route is the run from it to the machine, piece by piece in block coordinates, each piece touching the next:
	// wall_run (a conduit on a wall face), floor_channel (a flush channel on the floor) or hidden (inside solid wall or the
	// declared cavity). Cavity and Access (built_in) name the wall block's own cavity body and its service access (a panel
	// body or use).
	Source string            `json:"source"`
	Route  []BuilderRunPiece `json:"route"`
	Cavity string            `json:"cavity,omitempty"`
	Access string            `json:"access,omitempty"`
}

// BuilderRunPiece is one piece of a power run: its kind and its box; in a placed machine, also the id of the body that draws it.
type BuilderRunPiece struct {
	ID   string     `json:"id,omitempty"`
	Kind string     `json:"kind"`
	Box  BuilderBox `json:"box"`
}

// BuilderVending is the level rule for the system vending machines (torgomat v2): one machine per so many expected people of a
// place, its size, the free queue in front, the service way beside it, its load on the 24 V network.
type BuilderVending struct {
	PeoplePerMachine int    `json:"people_per_machine"`
	Width            int    `json:"width_mm"`
	Depth            int    `json:"depth_mm"`
	Height           int    `json:"height_mm"`
	QueueDepth       int    `json:"queue_depth_mm"`
	ServiceWidth     int    `json:"service_width_mm"`
	Load             int    `json:"load_w"`
	Reason           string `json:"reason"`
}

// BuilderVend is one placed machine with what its checks need.
type BuilderVend struct {
	ID      string            `json:"id"`
	Block   string            `json:"block"`
	Mount   string            `json:"mount"`
	Box     BuilderBox        `json:"box"`
	Queue   BuilderBox        `json:"queue"`
	Service BuilderPoint      `json:"service"`
	Facing  int               `json:"facing"`
	Wall    string            `json:"wall"`
	Power   string            `json:"power"`
	Load    int               `json:"load_w"`
	Mode    string            `json:"mode"`
	At      BuilderPoint      `json:"at"` // the middle of the machine's back, at the floor
	Source  string            `json:"source"`
	Route   []BuilderRunPiece `json:"route"`
	Cavity  string            `json:"cavity,omitempty"`
	Access  string            `json:"access,omitempty"`
	People  int               `json:"people"`
}
type BuilderVertical struct {
	ID       string         `json:"id"`
	Kind     string         `json:"kind"`
	Model    string         `json:"model"`
	Nodes    []BuilderPoint `json:"nodes"`
	Width    int            `json:"width_mm"`
	Headroom int            `json:"headroom_mm"`
}
type BuilderKind struct {
	ID            string           `json:"id"`
	Roles         []string         `json:"roles"`
	Purpose       string           `json:"purpose"`
	Owner         string           `json:"owner"`
	State         string           `json:"state"`
	Frequency     int              `json:"frequency"`
	Min           int              `json:"min"`
	Max           int              `json:"max"`
	Rotations     []int            `json:"rotations"`
	PaintVariants []string         `json:"paint_variants"`
	Variants      []BuilderVariant `json:"variants"`
	Closure       string           `json:"unused_closure"`
}
type BuilderNode struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Role string `json:"role"`
}
type BuilderLink struct {
	A     string `json:"a"`
	PortA string `json:"port_a"`
	B     string `json:"b"`
	PortB string `json:"port_b"`
	Route string `json:"route"`
}
type BuilderPlacement struct {
	ID       string       `json:"id"`
	Kind     string       `json:"kind"`
	Variant  string       `json:"variant"`
	At       BuilderPoint `json:"at"`
	Rotation int          `json:"rotation"`
	Paint    int          `json:"paint"`
	Pinned   bool         `json:"pinned"`
}
type BuilderCargo struct {
	ID     string    `json:"id"`
	Area   PieceRect `json:"area"`
	Height int       `json:"height_mm"`
	Kinds  []string  `json:"kinds"`
	Count  int       `json:"count"`
	Gap    int       `json:"gap_cells"`
}
type BuilderLimits struct {
	MinRoute         int `json:"min_route_mm"`
	MaxRoute         int `json:"max_route_mm"`
	MinLoops         int `json:"min_loops"`
	MaxDeadEnds      int `json:"max_dead_ends"`
	MaxOpenRun       int `json:"max_open_run_mm"`
	MinCoverPermille int `json:"min_cover_permille"`
	MaxCoverPermille int `json:"max_cover_permille"`
	MaxSightline     int `json:"max_sightline_mm"`
	MaxChokes        int `json:"max_chokes"`
	Triangles        int `json:"triangles"`
	Disk             int `json:"disk_bytes"`
	VRAM             int `json:"vram_bytes"`
	// the shared kit (ready elements) has its own budget, not the level's: what a level draws of it is counted apart
	KitDisk int `json:"kit_disk_bytes"`
	KitVRAM int `json:"kit_vram_bytes"`
}
type BuilderLevel struct {
	ID       string             `json:"id"`
	Seed     uint64             `json:"seed"`
	Width    int                `json:"width"`
	Depth    int                `json:"depth"`
	Fog      int                `json:"fog_band_cells"`
	Attempts int                `json:"max_attempts"`
	Anchor   BuilderPoint       `json:"anchor"`
	Nodes    []BuilderNode      `json:"nodes"`
	Links    []BuilderLink      `json:"links"`
	Limits   BuilderLimits      `json:"limits"`
	Pins     []BuilderPlacement `json:"pins"`
	Frozen   *BuilderLayout     `json:"frozen,omitempty"`
	// Guards stand at their posts (a Life actor of the world: the id of an authored person, re-seated on this level) when the level
	// is the frozen test start: posts are known cells only of an authored (frozen) layout.
	Guards []BuilderGuard `json:"guards,omitempty"`
	// NameKey is the text key of the level's name (CUE {key, context, ru, en}, content/world/pieces_localization.cue): the HUD and the
	// journey show it; without one the level shows its id (a developer's generated level).
	NameKey string `json:"name_key,omitempty"`
}

// BuilderGuard is one post: the actor and the point (millimetres, the floor's height as z) where it stands.
type BuilderGuard struct {
	Actor string       `json:"actor"`
	At    BuilderPoint `json:"at"`
}
type BuilderCatalog struct {
	Version      string            `json:"version"`
	Grid         int               `json:"grid_mm"`
	BodyRadius   int               `json:"body_radius_mm"`
	BodyHeight   int               `json:"body_height_mm"`
	CartWidth    int               `json:"cart_width_mm"`
	WallHeight   int               `json:"wall_height_mm"`
	Kinds        []BuilderKind     `json:"kinds"`
	Levels       []BuilderLevel    `json:"levels"`
	Assets       []BuilderAsset    `json:"assets"`
	Pieces       *PieceCatalog     `json:"pieces,omitempty"`
	Cover        PieceCoverRule    `json:"cover"`
	Resources    []BuilderResource `json:"resources"`
	CutawayStub  int               `json:"cutaway_stub_mm"`  // from CUE world.camera_cutaway.stub_m (ANG fills it)
	CutawayReach int               `json:"cutaway_reach_mm"` // from CUE world.camera_cutaway.reach_m
	Vending      *BuilderVending   `json:"vending,omitempty"`
}
type BuilderResource struct {
	ID        string `json:"id"`
	Resource  string `json:"resource"`
	PlanZSign int    `json:"plan_z_sign"`
}
type BuilderMetrics struct {
	Route         int `json:"route_mm"`
	Loops         int `json:"loops"`
	DeadEnds      int `json:"dead_ends"`
	OpenRun       int `json:"open_run_mm"`
	CoverPermille int `json:"cover_permille"`
	Sightline     int `json:"sightline_mm"`
	Chokes        int `json:"chokes"`
	Triangles     int `json:"triangles"`
	Disk          int `json:"disk_bytes"`
	VRAM          int `json:"vram_bytes"`
	KitDisk       int `json:"kit_disk_bytes"`
	KitVRAM       int `json:"kit_vram_bytes"`
}
type BuilderWalkCell struct {
	At      BuilderPoint `json:"at"`
	Surface string       `json:"surface"`
	Block   string       `json:"block"`
}
type BuilderLayout struct {
	Level          string             `json:"level"`
	Seed           uint64             `json:"seed"`
	CatalogVersion string             `json:"catalog_version"`
	Width          int                `json:"width"`
	Depth          int                `json:"depth"`
	Fog            int                `json:"fog_band_cells"`
	Attempts       int                `json:"attempts"`
	Graph          []BuilderLink      `json:"graph"`
	Blocks         []BuilderPlacement `json:"blocks"`
	Ports          []BuilderPort      `json:"ports"`
	Surfaces       []BuilderSurface   `json:"surfaces"`
	Bodies         []BuilderBody      `json:"bodies"`
	Models         []BuilderModel     `json:"models"`
	Uses           []BuilderUse       `json:"uses"`
	Reserves       []BuilderBody      `json:"reserves"`
	Walk           []BuilderWalkCell  `json:"walk"`
	Metrics        BuilderMetrics     `json:"metrics"`
	Assets         []BuilderAssetRef  `json:"assets"`
	Vertical       []BuilderVertical  `json:"vertical"`
	Vending        []BuilderVend      `json:"vending,omitempty"`
}

// BuilderSave keeps the already expanded layout and the exact immutable
// geometry/rule catalog it was checked with, both gzipped (a save has a size cap, and the layout alone is
// over a megabyte of JSON). Catalog updates never re-roll it.
type BuilderSave struct {
	Schema      string `json:"schema"`
	Level       string `json:"level"`
	Seed        uint64 `json:"seed"`
	Version     string `json:"catalog_version"`
	LayoutGzip  []byte `json:"layout_gzip"`
	LayoutSHA   string `json:"layout_sha256"`
	CatalogGzip []byte `json:"catalog_gzip"`
	CatalogSHA  string `json:"catalog_sha256"`
}

func builderGzip(raw []byte) ([]byte, string, error) {
	sum := sha256.Sum256(raw)
	var buf bytes.Buffer
	w, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, "", err
	}
	if _, err = w.Write(raw); err != nil {
		return nil, "", err
	}
	if err = w.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), hex.EncodeToString(sum[:]), nil
}
func builderGunzip(packed []byte, want string, limit int, what string) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	closeErr := r.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if len(raw) > limit {
		return nil, fmt.Errorf("builder save: expanded %s size", what)
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != want {
		return nil, fmt.Errorf("builder save: %s fingerprint", what)
	}
	return raw, nil
}
func (c BuilderCatalog) SaveLayout(l BuilderLayout) (BuilderSave, error) {
	if err := c.Check(l); err != nil {
		return BuilderSave{}, err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return BuilderSave{}, err
	}
	catalog, catalogSum, err := builderGzip(raw)
	if err != nil {
		return BuilderSave{}, err
	}
	layoutRaw, err := BuilderBytes(l)
	if err != nil {
		return BuilderSave{}, err
	}
	layout, layoutSum, err := builderGzip(layoutRaw)
	if err != nil {
		return BuilderSave{}, err
	}
	return BuilderSave{Schema: "builder.save.v2", Level: l.Level, Seed: l.Seed, Version: c.Version, LayoutGzip: layout, LayoutSHA: layoutSum, CatalogGzip: catalog, CatalogSHA: catalogSum}, nil
}

// FrozenSave is the save of a frozen (authored) layout: it names the level, the catalog version and the layout's hash and keeps no
// copy of either. The layout and the catalog come from the world the server runs; the hash and the version tell the save that the
// world is still the one it was made in. The layout's full check is the generator's (every generate checks every frozen level).
func (c BuilderCatalog) FrozenSave(l BuilderLayout) (BuilderSave, error) {
	d, ok := c.Level(l.Level)
	if !ok || d.Frozen == nil || BuilderHash(*d.Frozen) != BuilderHash(l) {
		return BuilderSave{}, errors.New("builder: only the level's own frozen layout has a frozen save")
	}
	return BuilderSave{Schema: "builder.save.v3", Level: l.Level, Seed: l.Seed, Version: c.Version, LayoutSHA: BuilderHash(l)}, nil
}

// RestoreFrozen returns the frozen layout a v3 save names, from the running catalog; it is an error when the catalog or the layout is
// not the one the save was made with.
func (s BuilderSave) RestoreFrozen(c BuilderCatalog) (BuilderLayout, error) {
	if s.Schema != "builder.save.v3" || len(s.LayoutGzip) != 0 || len(s.CatalogGzip) != 0 {
		return BuilderLayout{}, errors.New("builder save: schema")
	}
	l, ok, err := c.FrozenLayout(s.Level)
	if err != nil {
		return l, err
	}
	if !ok || s.Version != c.Version || s.Seed != l.Seed || s.LayoutSHA != BuilderHash(l) {
		return l, errors.New("builder save: the frozen layout or the catalog is not the one the save was made in")
	}
	return l, nil
}

// FrozenLayout is the authored layout of a level (CUE `frozen:`), without the full check (the generator's job): its catalog version
// must be the running one, so a catalog change makes the layout stale until it is frozen again.
func (c BuilderCatalog) FrozenLayout(id string) (BuilderLayout, bool, error) {
	d, ok := c.Level(id)
	if !ok || d.Frozen == nil {
		return BuilderLayout{}, false, nil
	}
	out := *d.Frozen
	if out.CatalogVersion != c.Version {
		return out, true, fmt.Errorf("builder: the frozen layout of %s is from catalog %s, the catalog is %s: freeze it again (level.sh freeze)", id, out.CatalogVersion, c.Version)
	}
	return out, true, nil
}

func (s BuilderSave) Restore() (BuilderCatalog, BuilderLayout, error) {
	var c BuilderCatalog
	var l BuilderLayout
	if s.Schema != "builder.save.v2" || len(s.CatalogGzip) > 3<<20 || len(s.LayoutGzip) > 1<<20 {
		return c, l, errors.New("builder save: schema/size")
	}
	raw, err := builderGunzip(s.CatalogGzip, s.CatalogSHA, 32<<20, "catalog")
	if err != nil {
		return c, l, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err = d.Decode(&c); err != nil {
		return c, l, err
	}
	if err = c.ValidateCatalog(); err != nil {
		return c, l, err
	}
	layoutRaw, err := builderGunzip(s.LayoutGzip, s.LayoutSHA, 16<<20, "layout")
	if err != nil {
		return c, l, err
	}
	d = json.NewDecoder(bytes.NewReader(layoutRaw))
	d.DisallowUnknownFields()
	if err = d.Decode(&l); err != nil {
		return c, l, err
	}
	if l.CatalogVersion != c.Version || s.Version != c.Version || s.Level != l.Level || s.Seed != l.Seed {
		return c, l, errors.New("builder save: version mismatch")
	}
	return c, l, c.Check(l)
}

type BuilderFailure struct {
	Seed   uint64       `json:"seed"`
	Check  string       `json:"check"`
	Pair   [2]string    `json:"pair"`
	At     BuilderPoint `json:"at_mm"`
	Detail string       `json:"detail"`
	Frame  string       `json:"frame,omitempty"`
}

func (e *BuilderFailure) Error() string {
	return fmt.Sprintf("seed %d %s [%s / %s] at (%d,%d,%d)mm: %s", e.Seed, e.Check, e.Pair[0], e.Pair[1], e.At.X, e.At.Y, e.At.Z, e.Detail)
}
func builderFail(l BuilderLayout, check, a, b string, p BuilderPoint, detail string) error {
	return &BuilderFailure{Seed: l.Seed, Check: check, Pair: [2]string{a, b}, At: p, Detail: detail}
}

func (c BuilderCatalog) Level(id string) (BuilderLevel, bool) {
	for _, l := range c.Levels {
		if l.ID == id {
			return l, true
		}
	}
	return BuilderLevel{}, false
}
func (c BuilderCatalog) Kind(id string) (BuilderKind, bool) {
	for _, k := range c.Kinds {
		if k.ID == id {
			return k, true
		}
	}
	return BuilderKind{}, false
}
func (k BuilderKind) Variant(id string) (BuilderVariant, bool) {
	for _, v := range k.Variants {
		if v.ID == id {
			return v, true
		}
	}
	return BuilderVariant{}, false
}
func (c BuilderCatalog) Asset(id string) (BuilderAsset, bool) {
	for _, a := range c.Assets {
		if a.ID == id {
			return a, true
		}
	}
	return BuilderAsset{}, false
}

type builderRNG uint64

func (r *builderRNG) next() uint64 {
	*r += 0x9e3779b97f4a7c15
	z := uint64(*r)
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}
func builderStream(seed uint64, name string) builderRNG {
	h := sha256.Sum256([]byte(name))
	v := seed
	for i := 0; i < 8; i++ {
		v ^= uint64(h[i]) << uint(i*8)
	}
	return builderRNG(v)
}
func BuilderBytes(l BuilderLayout) ([]byte, error) { return json.Marshal(l) }
func BuilderHash(l BuilderLayout) string {
	b, _ := BuilderBytes(l)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func (c BuilderCatalog) ValidateCatalog() error {
	if c.CutawayStub <= 0 || c.CutawayReach <= 0 {
		return errors.New("builder: the camera cutaway numbers (CUE world.camera_cutaway) are missing")
	}
	if c.Version == "" || c.Grid != 500 || c.BodyRadius < 100 || c.BodyRadius >= 250 || c.BodyHeight < 1650 || c.CartWidth < 1000 || c.WallHeight < c.BodyHeight {
		return errors.New("builder: invalid grid/body/cart/wall constants")
	}
	seen := map[string]bool{}
	for _, k := range c.Kinds {
		if k.ID == "" || seen[k.ID] || k.Purpose == "" || k.Owner == "" || k.State == "" || k.Closure == "" || k.Frequency < 1 || k.Min < 0 || k.Max < k.Min || len(k.Rotations) == 0 || len(k.PaintVariants) == 0 || len(k.Variants) == 0 {
			return fmt.Errorf("builder kind %s: identity, purpose or variants", k.ID)
		}
		seen[k.ID] = true
		for _, rotation := range k.Rotations {
			if rotation != 0 && rotation != 90 && rotation != 180 && rotation != 270 {
				return fmt.Errorf("builder kind %s: rotation", k.ID)
			}
		}
		ids := map[string]bool{}
		for _, v := range k.Variants {
			if ids[v.ID] || v.ID == "" || v.Size.X <= 0 || v.Size.Y <= 0 || v.Size.X%c.Grid != 0 || v.Size.Y%c.Grid != 0 {
				return fmt.Errorf("builder kind %s variant %s: off shared grid", k.ID, v.ID)
			}
			ids[v.ID] = true
			ports := map[string]bool{}
			for _, p := range v.Ports {
				if p.ID == "" || ports[p.ID] || !slices.Contains([]string{"open", "door", "gate", "stair", "platform", "cable", "pipe"}, p.Kind) || !slices.Contains([]string{"north", "east", "south", "west", "up", "down"}, p.Side) || p.Direction == "" || p.Width < 1 || p.Height < 1 {
					return fmt.Errorf("builder %s.%s port %s: invalid connector", k.ID, v.ID, p.ID)
				}
				ports[p.ID] = true
				if p.Kind != "cable" && p.Kind != "pipe" && (p.Width < c.CartLane() || p.Height < c.BodyHeight) {
					return fmt.Errorf("builder %s.%s port %s: body/cart clearance", k.ID, v.ID, p.ID)
				}
			}
			for _, link := range v.Vertical {
				if builderIsAccess(link.Kind) {
					if _, _, err := c.accessLinkNorms(v.Models, link); err != nil {
						return fmt.Errorf("builder %s.%s vertical %s: %w", k.ID, v.ID, link.ID, err)
					}
				}
			}
		}
	}
	for _, a := range c.Assets {
		if err := a.Validate(); err != nil {
			return err
		}
	}
	// The shared kit has its own budget (a level's own budget counts only its own painted and background data): all the
	// kit's ready elements together, imported size (BC7 with mips for textures), not what one seed happens to draw.
	kitDisk, kitVRAM := 0, 0
	kitTextures := map[string]bool{}
	for _, a := range c.Assets {
		if !strings.HasPrefix(a.Resource, "res://builder-kit/") {
			continue
		}
		kitDisk += a.Disk
		for _, t := range a.Textures {
			if kitTextures[t.SHA] {
				continue
			}
			kitTextures[t.SHA] = true
			kitVRAM += t.VRAM
			if t.External {
				kitDisk += t.Width * t.Height * 4 / 3
			}
		}
	}
	for _, d := range c.Levels {
		if d.ID == "" || d.Attempts < 1 || d.Width < 1 || d.Depth < 1 || d.Fog < 1 {
			return fmt.Errorf("builder level %s: bounds/search", d.ID)
		}
		if d.Limits.KitDisk > 0 && kitDisk > d.Limits.KitDisk || d.Limits.KitVRAM > 0 && kitVRAM > d.Limits.KitVRAM {
			return fmt.Errorf("builder %s: the shared kit is over its budget (%d bytes on disk, %d in video memory)", d.ID, kitDisk, kitVRAM)
		}
		nodes := map[string]bool{}
		count := map[string]int{}
		for _, n := range d.Nodes {
			if nodes[n.ID] || n.ID == "" {
				return fmt.Errorf("builder %s: duplicate graph node", d.ID)
			}
			nodes[n.ID] = true
			k, ok := c.Kind(n.Kind)
			if !ok || !slices.Contains(k.Roles, n.Role) {
				return fmt.Errorf("builder node %s: kind/role", n.ID)
			}
			count[k.ID]++
		}
		for _, k := range c.Kinds {
			if count[k.ID] < k.Min || count[k.ID] > k.Max {
				return fmt.Errorf("builder %s: kind %s count", d.ID, k.ID)
			}
		}
		for _, e := range d.Links {
			if !nodes[e.A] || !nodes[e.B] || e.A == e.B || e.PortA == "" || e.PortB == "" || !slices.Contains([]string{"loud", "quiet", "service", "power", "pipe"}, e.Route) {
				return fmt.Errorf("builder %s: invalid graph edge", d.ID)
			}
		}
	}
	return nil
}

func (c BuilderCatalog) Assemble(id string, seed uint64, pins []BuilderPlacement) (BuilderLayout, error) {
	d, ok := c.Level(id)
	if !ok {
		return BuilderLayout{}, fmt.Errorf("builder: unknown level %q", id)
	}
	if err := c.ValidateCatalog(); err != nil {
		return BuilderLayout{}, err
	}
	if d.Frozen != nil {
		out, _, err := c.FrozenLayout(id)
		if err != nil {
			return out, err
		}
		if err := c.Check(out); err != nil {
			return out, err
		}
		return out, nil
	}
	plan := builderStream(seed, "plan")
	paint := builderStream(seed, "paint")
	chosen := map[string]BuilderPlacement{}
	fixed := map[string]BuilderPlacement{}
	for _, p := range append(append([]BuilderPlacement{}, d.Pins...), pins...) {
		if _, exists := fixed[p.ID]; exists {
			return BuilderLayout{}, fmt.Errorf("builder: duplicate pin %s", p.ID)
		}
		p.Pinned = true
		fixed[p.ID] = p
	}
	nodes := append([]BuilderNode{}, d.Nodes...) // CUE node order is the stable search order; links exist before geometry.
	for id := range fixed {
		if !slices.ContainsFunc(nodes, func(n BuilderNode) bool { return n.ID == id }) {
			return BuilderLayout{}, fmt.Errorf("builder: unknown pin %s", id)
		}
	}
	attempts := 0
	var last error
	var result BuilderLayout
	var rejected BuilderLayout
	var solve func(int) bool
	solve = func(index int) bool {
		if index == len(nodes) {
			localPaint := paint
			l, err := c.expand(d, seed, chosen, attempts, &localPaint)
			if err == nil {
				l.Metrics, err = c.Measure(l)
			}
			if err == nil {
				err = c.Check(l)
			}
			if err != nil {
				rejected = l
				last = err
				return false
			}
			result = l
			return true
		}
		n := nodes[index]
		k, _ := c.Kind(n.Kind)
		var options []BuilderPlacement
		if pin, ok := fixed[n.ID]; ok {
			if pin.Kind != n.Kind {
				last = fmt.Errorf("builder pin %s: kind mismatch", n.ID)
				return false
			}
			options = []BuilderPlacement{pin}
		} else {
			variants := append([]BuilderVariant{}, k.Variants...)
			builderShuffle(&plan, variants)
			for _, v := range variants {
				for _, rot := range k.Rotations {
					p := BuilderPlacement{ID: n.ID, Kind: n.Kind, Variant: v.ID, Rotation: rot}
					if index == 0 {
						p.At = d.Anchor
						options = append(options, p)
						continue
					}
					for _, e := range d.Links {
						own, other, port, otherPort := e.A, e.B, e.PortA, e.PortB
						if own != n.ID {
							own, other, port, otherPort = e.B, e.A, e.PortB, e.PortA
						}
						if own != n.ID {
							continue
						}
						q, exists := chosen[other]
						if !exists {
							continue
						}
						a, yes := c.port(p, port)
						b, yes2 := c.port(q, otherPort)
						if !yes || !yes2 || !builderPortsFit(a, b) {
							continue
						}
						p.At = builderSub(b.At, a.At)
						options = append(options, p)
						break
					}
				}
			}
		}
		for _, p := range options {
			attempts++
			if attempts > d.Attempts {
				last = fmt.Errorf("builder seed %d: search exhausted after %d attempts: %v", seed, d.Attempts, last)
				return false
			}
			if !c.candidate(d, p, chosen) {
				continue
			}
			chosen[n.ID] = p
			if solve(index + 1) {
				return true
			}
			delete(chosen, n.ID)
		}
		return false
	}
	if !solve(0) {
		if last == nil {
			last = fmt.Errorf("builder seed %d: no matching block/connector assignment after %d attempts", seed, attempts)
		}
		return rejected, last
	}
	return result, nil
}
func builderShuffle[T any](r *builderRNG, a []T) {
	for i := len(a) - 1; i > 0; i-- {
		j := int(r.next() % uint64(i+1))
		a[i], a[j] = a[j], a[i]
	}
}
func builderAdd(a, b BuilderPoint) BuilderPoint { return BuilderPoint{a.X + b.X, a.Y + b.Y, a.Z + b.Z} }
func builderSub(a, b BuilderPoint) BuilderPoint { return BuilderPoint{a.X - b.X, a.Y - b.Y, a.Z - b.Z} }
func builderRot(p BuilderPoint, angle int) BuilderPoint {
	switch angle {
	case 90:
		return BuilderPoint{-p.Y, p.X, p.Z}
	case 180:
		return BuilderPoint{-p.X, -p.Y, p.Z}
	case 270:
		return BuilderPoint{p.Y, -p.X, p.Z}
	}
	return p
}
func builderSide(s string, rot int) string {
	a := []string{"north", "east", "south", "west"}
	i := slices.Index(a, s)
	if i < 0 {
		return s
	}
	return a[(i+rot/90)%4]
}
func builderPortsFit(a, b BuilderPort) bool {
	return a.Kind == b.Kind && a.Width == b.Width && a.Height == b.Height && a.Network == b.Network && ((a.Side == "up" && b.Side == "down") || (a.Side == "down" && b.Side == "up") || (builderSide(a.Side, 180) == b.Side)) && (a.Direction == "both" || b.Direction == "both" || a.Direction != b.Direction)
}
func (c BuilderCatalog) port(p BuilderPlacement, id string) (BuilderPort, bool) {
	k, ok := c.Kind(p.Kind)
	if !ok {
		return BuilderPort{}, false
	}
	v, ok := k.Variant(p.Variant)
	if !ok {
		return BuilderPort{}, false
	}
	for _, q := range v.Ports {
		if q.ID == id {
			q.At = builderAdd(p.At, builderRot(q.At, p.Rotation))
			q.Side = builderSide(q.Side, p.Rotation)
			return q, true
		}
	}
	return BuilderPort{}, false
}
func (c BuilderCatalog) placementBox(p BuilderPlacement) BuilderBox {
	k, _ := c.Kind(p.Kind)
	v, _ := k.Variant(p.Variant)
	b := BuilderBox{Max: v.Size}
	return builderTransformBox(b, p.At, p.Rotation)
}
func (c BuilderCatalog) candidate(d BuilderLevel, p BuilderPlacement, others map[string]BuilderPlacement) bool {
	if p.At.X%c.Grid != 0 || p.At.Y%c.Grid != 0 {
		return false
	}
	k, ok := c.Kind(p.Kind)
	if !ok || !slices.Contains(k.Rotations, p.Rotation) {
		return false
	}
	if _, ok = k.Variant(p.Variant); !ok {
		return false
	}
	b := c.placementBox(p)
	if b.Min.X < d.Fog*c.Grid || b.Min.Y < d.Fog*c.Grid || b.Max.X > (d.Width-d.Fog)*c.Grid || b.Max.Y > (d.Depth-d.Fog)*c.Grid {
		return false
	}
	for _, q := range others {
		if builderOverlap3(b, c.placementBox(q)) {
			return false
		}
	}
	for _, e := range d.Links {
		own, other, port, otherPort := e.A, e.B, e.PortA, e.PortB
		if own != p.ID {
			own, other, port, otherPort = e.B, e.A, e.PortB, e.PortA
		}
		if own != p.ID {
			continue
		}
		q, exists := others[other]
		if !exists {
			continue
		}
		a, yes := c.port(p, port)
		b, yes2 := c.port(q, otherPort)
		if !yes || !yes2 || !builderPortsFit(a, b) || a.At != b.At {
			return false
		}
	}
	return true
}

// SplitGeometry takes the evaluated meshes out of the catalog and returns them: the ordinary game's world.json carries only
// the fingerprints, sizes and bounds of the assets, the meshes live in their own file that only the builder reads.
func (c *BuilderCatalog) SplitGeometry() []BuilderAsset {
	full := append([]BuilderAsset{}, c.Assets...)
	stripped := make([]BuilderAsset, len(c.Assets))
	for i, a := range c.Assets {
		a.Meshes = nil
		a.Apertures = nil
		stripped[i] = a
	}
	c.Assets = stripped
	return full
}

// JoinGeometry puts the meshes back; every asset must be the same immutable file (SHA-256) the catalog names.
func (c BuilderCatalog) JoinGeometry(full []BuilderAsset) (BuilderCatalog, error) {
	out := c
	out.Assets = make([]BuilderAsset, len(c.Assets))
	for i, a := range c.Assets {
		found := false
		for _, f := range full {
			if f.ID == a.ID {
				if f.SHA != a.SHA {
					return c, fmt.Errorf("builder geometry of %s is not the catalog's file", a.ID)
				}
				out.Assets[i] = f
				found = true
				break
			}
		}
		if !found {
			return c, fmt.Errorf("builder geometry of %s is missing", a.ID)
		}
	}
	return out, out.ValidateCatalog()
}
