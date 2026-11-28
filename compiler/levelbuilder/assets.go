package levelbuilder

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

type builderGLTF struct {
	Scene  int `json:"scene"`
	Scenes []struct {
		Nodes []int `json:"nodes"`
	} `json:"scenes"`
	Nodes []struct {
		Name        string    `json:"name"`
		Mesh        *int      `json:"mesh"`
		Children    []int     `json:"children"`
		Matrix      []float64 `json:"matrix"`
		Translation []float64 `json:"translation"`
		Rotation    []float64 `json:"rotation"`
		Scale       []float64 `json:"scale"`
	} `json:"nodes"`
	Meshes []struct {
		Primitives []struct {
			Attributes map[string]int `json:"attributes"`
			Indices    *int           `json:"indices"`
			Material   *int           `json:"material"`
			Mode       *int           `json:"mode"`
		} `json:"primitives"`
	} `json:"meshes"`
	Accessors []struct {
		BufferView int             `json:"bufferView"`
		Offset     int             `json:"byteOffset"`
		Component  int             `json:"componentType"`
		Count      int             `json:"count"`
		Type       string          `json:"type"`
		Sparse     json.RawMessage `json:"sparse"`
	} `json:"accessors"`
	Views []struct {
		Buffer int `json:"buffer"`
		Offset int `json:"byteOffset"`
		Length int `json:"byteLength"`
		Stride int `json:"byteStride"`
	} `json:"bufferViews"`
	Materials []struct {
		Alpha string `json:"alphaMode"`
	} `json:"materials"`
	Images []struct {
		View *int   `json:"bufferView"`
		URI  string `json:"uri"`
	} `json:"images"`
}
type builderMatrix [16]float64

func builderIdentity() builderMatrix {
	return builderMatrix{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
}
func builderMultiply(a, b builderMatrix) (out builderMatrix) {
	for row := range 4 {
		for col := range 4 {
			for k := range 4 {
				out[col*4+row] += a[k*4+row] * b[col*4+k]
			}
		}
	}
	return
}
func builderTRS(t, r, s []float64) builderMatrix {
	m := builderIdentity()
	if len(r) == 4 {
		x, y, z, w := r[0], r[1], r[2], r[3]
		n := math.Sqrt(x*x + y*y + z*z + w*w)
		if n == 0 {
			n = 1
		}
		x, y, z, w = x/n, y/n, z/n, w/n
		m = builderMatrix{1 - 2*(y*y+z*z), 2 * (x*y + z*w), 2 * (x*z - y*w), 0, 2 * (x*y - z*w), 1 - 2*(x*x+z*z), 2 * (y*z + x*w), 0, 2 * (x*z + y*w), 2 * (y*z - x*w), 1 - 2*(x*x+y*y), 0, 0, 0, 0, 1}
	}
	if len(s) == 3 {
		for col := range 3 {
			for row := range 3 {
				m[col*4+row] *= s[col]
			}
		}
	}
	if len(t) == 3 {
		m[12], m[13], m[14] = t[0], t[1], t[2]
	}
	return m
}

// ReadAsset evaluates a GLB, retaining the client's exact hierarchy and mesh
// triangles. Textures are measured from their real PNG headers, never budgets
// declared by the author. It performs no Blender editing or re-export.
func ReadAsset(root, id, resource string) (BuilderAsset, error) {
	return ReadAssetBasis(root, id, resource, 1)
}
func ReadAssetBasis(root, id, resource string, planZSign int) (BuilderAsset, error) {
	a := BuilderAsset{BuilderAssetRef: BuilderAssetRef{ID: id, Resource: resource, PlanZSign: planZSign}}
	if planZSign != 1 && planZSign != -1 {
		return a, fmt.Errorf("builder asset %s: explicit plan basis required", id)
	}
	if !strings.HasPrefix(resource, "res://") || strings.Contains(resource, "..") || filepath.Ext(resource) != ".glb" {
		return a, fmt.Errorf("builder asset %s: expected local GLB", id)
	}
	path := filepath.Join(root, strings.TrimPrefix(resource, "res://"))
	raw, err := os.ReadFile(path)
	if err != nil {
		return a, err
	}
	hash := sha256.Sum256(raw)
	a.SHA = hex.EncodeToString(hash[:])
	a.Disk = len(raw)
	if len(raw) < 20 || binary.LittleEndian.Uint32(raw) != 0x46546c67 || binary.LittleEndian.Uint32(raw[4:]) != 2 || int(binary.LittleEndian.Uint32(raw[8:])) != len(raw) {
		return a, fmt.Errorf("builder asset %s: malformed GLB", id)
	}
	var doc, b []byte
	for pos := 12; pos < len(raw); {
		if pos+8 > len(raw) {
			return a, fmt.Errorf("builder asset %s: GLB chunk", id)
		}
		n := int(binary.LittleEndian.Uint32(raw[pos:]))
		tag := binary.LittleEndian.Uint32(raw[pos+4:])
		pos += 8
		if n < 0 || pos+n > len(raw) {
			return a, fmt.Errorf("builder asset %s: GLB length", id)
		}
		switch tag {
		case 0x4e4f534a:
			doc = raw[pos : pos+n]
		case 0x004e4942:
			b = raw[pos : pos+n]
		}
		pos += n
	}
	var g builderGLTF
	if err = json.Unmarshal(doc, &g); err != nil {
		return a, err
	}
	access := func(index int) ([][]float64, error) {
		if index < 0 || index >= len(g.Accessors) {
			return nil, fmt.Errorf("accessor index")
		}
		s := g.Accessors[index]
		if len(s.Sparse) > 0 || s.BufferView < 0 || s.BufferView >= len(g.Views) {
			return nil, fmt.Errorf("sparse/invalid view")
		}
		v := g.Views[s.BufferView]
		if v.Buffer != 0 {
			return nil, fmt.Errorf("external mesh buffer")
		}
		width := map[string]int{"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4}[s.Type]
		size := map[int]int{5120: 1, 5121: 1, 5122: 2, 5123: 2, 5125: 4, 5126: 4}[s.Component]
		if width == 0 || size == 0 || s.Count < 0 {
			return nil, fmt.Errorf("accessor component")
		}
		stride := v.Stride
		if stride == 0 {
			stride = width * size
		}
		out := make([][]float64, s.Count)
		for i := range s.Count {
			at := v.Offset + s.Offset + i*stride
			if at < 0 || at+width*size > len(b) || at+width*size > v.Offset+v.Length {
				return nil, fmt.Errorf("accessor outside buffer")
			}
			out[i] = make([]float64, width)
			for j := range width {
				p := b[at+j*size:]
				switch s.Component {
				case 5120:
					out[i][j] = float64(int8(p[0]))
				case 5121:
					out[i][j] = float64(p[0])
				case 5122:
					out[i][j] = float64(int16(binary.LittleEndian.Uint16(p)))
				case 5123:
					out[i][j] = float64(binary.LittleEndian.Uint16(p))
				case 5125:
					out[i][j] = float64(binary.LittleEndian.Uint32(p))
				case 5126:
					out[i][j] = float64(math.Float32frombits(binary.LittleEndian.Uint32(p)))
				}
			}
		}
		return out, nil
	}
	active := map[int]bool{}
	var jointStack []string
	seenBounds := false
	var visit func(int, builderMatrix) error
	visit = func(index int, parent builderMatrix) error {
		if index < 0 || index >= len(g.Nodes) || active[index] {
			return fmt.Errorf("node hierarchy")
		}
		active[index] = true
		defer delete(active, index)
		node := g.Nodes[index]
		jointStack = append(jointStack, node.Name)
		defer func() { jointStack = jointStack[:len(jointStack)-1] }()
		matrix := builderTRS(node.Translation, node.Rotation, node.Scale)
		if len(node.Matrix) > 0 {
			if len(node.Matrix) != 16 {
				return fmt.Errorf("node matrix")
			}
			copy(matrix[:], node.Matrix)
		}
		matrix = builderMultiply(parent, matrix)
		if node.Mesh != nil {
			if *node.Mesh < 0 || *node.Mesh >= len(g.Meshes) {
				return fmt.Errorf("mesh index")
			}
			for part, primitive := range g.Meshes[*node.Mesh].Primitives {
				if primitive.Mode != nil && *primitive.Mode != 4 {
					return fmt.Errorf("non-triangle primitive")
				}
				p, exists := primitive.Attributes["POSITION"]
				if !exists {
					return fmt.Errorf("missing positions")
				}
				vertices, e := access(p)
				if e != nil {
					return e
				}
				m := BuilderMesh{Name: fmt.Sprintf("%s/%d", node.Name, part), Opaque: true}
				m.Joints = append([]string{}, jointStack...)
				if primitive.Material != nil {
					if *primitive.Material < 0 || *primitive.Material >= len(g.Materials) {
						return fmt.Errorf("material index")
					}
					m.Opaque = g.Materials[*primitive.Material].Alpha != "BLEND"
				}
				for _, p := range vertices {
					if len(p) != 3 {
						return fmt.Errorf("position width")
					}
					x := matrix[0]*p[0] + matrix[4]*p[1] + matrix[8]*p[2] + matrix[12]
					y := matrix[1]*p[0] + matrix[5]*p[1] + matrix[9]*p[2] + matrix[13]
					z := matrix[2]*p[0] + matrix[6]*p[1] + matrix[10]*p[2] + matrix[14]
					if math.IsNaN(x) || math.IsNaN(y) || math.IsNaN(z) || math.Abs(x) > 1000 || math.Abs(y) > 1000 || math.Abs(z) > 1000 {
						return fmt.Errorf("nonfinite/outsize vertex")
					}
					q := BuilderPoint{int(math.Round(x * 1000)), planZSign * int(math.Round(z*1000)), int(math.Round(y * 1000))}
					m.Vertices = append(m.Vertices, q)
					if !seenBounds {
						a.Bounds = BuilderBox{q, q}
						seenBounds = true
					} else {
						a.Bounds.Min.X = min(a.Bounds.Min.X, q.X)
						a.Bounds.Min.Y = min(a.Bounds.Min.Y, q.Y)
						a.Bounds.Min.Z = min(a.Bounds.Min.Z, q.Z)
						a.Bounds.Max.X = max(a.Bounds.Max.X, q.X)
						a.Bounds.Max.Y = max(a.Bounds.Max.Y, q.Y)
						a.Bounds.Max.Z = max(a.Bounds.Max.Z, q.Z)
					}
				}
				if primitive.Indices != nil {
					indices, e := access(*primitive.Indices)
					if e != nil {
						return e
					}
					for _, p := range indices {
						if len(p) != 1 || p[0] != math.Trunc(p[0]) {
							return fmt.Errorf("noninteger index")
						}
						m.Indices = append(m.Indices, int(p[0]))
					}
				} else {
					for i := range m.Vertices {
						m.Indices = append(m.Indices, i)
					}
				}
				// Y-up glTF to the right-handed plan X/Y/Z-up frame swaps Y/Z.
				if planZSign == 1 {
					for i := 0; i < len(m.Indices); i += 3 {
						m.Indices[i+1], m.Indices[i+2] = m.Indices[i+2], m.Indices[i+1]
					}
				}
				a.Triangles += len(m.Indices) / 3
				a.Meshes = append(a.Meshes, m)
			}
		}
		for _, child := range node.Children {
			if err := visit(child, matrix); err != nil {
				return err
			}
		}
		return nil
	}
	if g.Scene < 0 || g.Scene >= len(g.Scenes) {
		return a, fmt.Errorf("builder asset %s: scene index", id)
	}
	for _, node := range g.Scenes[g.Scene].Nodes {
		if err = visit(node, builderIdentity()); err != nil {
			return a, fmt.Errorf("builder asset %s: %w", id, err)
		}
	}
	textures := map[[32]byte]bool{}
	for _, image := range g.Images {
		var png []byte
		format := "RGBA8"
		external := false
		if image.View != nil {
			if *image.View < 0 || *image.View >= len(g.Views) {
				return a, fmt.Errorf("builder asset %s: image view", id)
			}
			v := g.Views[*image.View]
			if v.Offset < 0 || v.Offset+v.Length > len(b) {
				return a, fmt.Errorf("builder image length")
			}
			png = b[v.Offset : v.Offset+v.Length]
		} else {
			if strings.Contains(image.URI, ":") || strings.Contains(image.URI, "..") || filepath.IsAbs(image.URI) {
				return a, fmt.Errorf("builder asset %s: nonlocal image", id)
			}
			png, err = os.ReadFile(filepath.Join(filepath.Dir(path), image.URI))
			if err != nil {
				return a, err
			}
			external = true
			settings, e := os.ReadFile(filepath.Join(filepath.Dir(path), image.URI) + ".import")
			if e != nil {
				return a, fmt.Errorf("builder asset %s: texture import contract missing: %w", id, e)
			}
			if strings.Contains(string(settings), "compress/mode=2") && strings.Contains(string(settings), "compress/high_quality=true") && strings.Contains(string(settings), "mipmaps/generate=true") {
				format = "BC7"
			}
		}
		key := sha256.Sum256(png)
		if textures[key] {
			continue
		}
		textures[key] = true
		if len(png) < 24 || string(png[:8]) != "\x89PNG\r\n\x1a\n" {
			return a, fmt.Errorf("builder asset %s: image is not measurable PNG", id)
		}
		w, h := int(binary.BigEndian.Uint32(png[16:])), int(binary.BigEndian.Uint32(png[20:]))
		if w < 1 || h < 1 || w > 4096 || h > 4096 {
			return a, fmt.Errorf("builder asset %s: texture budget", id)
		}
		vram := w * h * 4 * 4 / 3
		if format == "BC7" {
			vram = w * h * 4 / 3
		}
		a.VRAM += vram
		a.Textures = append(a.Textures, BuilderTexture{SHA: hex.EncodeToString(key[:]), Width: w, Height: h, Disk: len(png), VRAM: vram, External: external, Format: format})
	}
	return a, a.Validate()
}
