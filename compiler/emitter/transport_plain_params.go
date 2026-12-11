package emitter

import (
	"fmt"
	"strings"

	"github.com/strogmv/ang/angir/normalizer"
)

// plainParamParser parses a request field of one Go type from the text of a
// query parameter without @query or of a path parameter.
type plainParamParser struct {
	parse   string // the call, of v, that returns (value, error)
	value   string // the name the parsed value gets
	problem string // what the 400 answer says about the parameter
	pkg     string // the package parse calls; the handler file imports it
}

// plainParamParsers covers every scalar Go type a request field has (see
// IRTypeRefToGoType); string and any take the text as it is. A type missing
// here used to be assigned the raw string, which did not compile for int64
// and time.Time (backlog 60).
var plainParamParsers = map[string]plainParamParser{
	"int":       {parse: "strconv.Atoi(v)", value: "i", problem: "must be integer", pkg: "strconv"},
	"int64":     {parse: "strconv.ParseInt(v, 10, 64)", value: "i", problem: "must be integer", pkg: "strconv"},
	"float64":   {parse: "strconv.ParseFloat(v, 64)", value: "f", problem: "must be number", pkg: "strconv"},
	"bool":      {parse: "strconv.ParseBool(v)", value: "b", problem: "must be boolean", pkg: "strconv"},
	"time.Time": {parse: "time.Parse(time.RFC3339, v)", value: "t", problem: "must be an RFC 3339 time", pkg: "time"},
}

// plainParamPackage is the package the parse code of a field of goType
// calls, "" for text. The handler template imports only what it lists, and
// the handler files are only gofmt'ed.
func plainParamPackage(goType string) string {
	return plainParamParsers[goType].pkg
}

// plainParamImports is what the plain parameter code of one handler file
// calls: strconv, time, and errors for the 400 answer of either.
type plainParamImports struct {
	Strconv bool
	Time    bool
}

// addPathFields records the packages the code that fills fields named after
// a path parameter of path needs.
func (p *plainParamImports) addPathFields(path string, fields []normalizer.Field) {
	for _, f := range fields {
		if paramForField(path, f.Name) != "" {
			p.add(f.Type)
		}
	}
}

func (p *plainParamImports) add(goType string) {
	switch plainParamPackage(goType) {
	case "strconv":
		p.Strconv = true
	case "time":
		p.Time = true
	}
}

// Parses reports code that can answer 400, which needs the errors package.
func (p plainParamImports) Parses() bool {
	return p.Strconv || p.Time
}

// paramForField is the path parameter of path the field name fills ("" for
// none): the names compared without case and underscores.
func paramForField(path, field string) string {
	normalizedField := strings.ToLower(strings.ReplaceAll(field, "_", ""))
	for _, p := range pathParams(path) {
		if strings.ToLower(strings.ReplaceAll(p, "_", "")) == normalizedField {
			return p
		}
	}
	return ""
}

// renderPlainParamCode is the handler code that fills req.<Field> from the
// query parameter name (in "query": a GET input without @query) or the path
// parameter name (in "path"): parse it, answer 400 when it does not parse. A
// type neither text nor a scalar (a list, a map, an object) is an error: the
// generated assignment of the raw text would not compile.
func renderPlainParamCode(f normalizer.Field, in, name string) (string, error) {
	return renderPlainParamCodeTo("req", f, in, name)
}

// renderPlainParamCodeTo is renderPlainParamCode filling target.<Field>: the
// auth.check request (authReq) of an HTTP or WebSocket handler, req of a
// WebSocket handler (backlog 86).
func renderPlainParamCodeTo(target string, f normalizer.Field, in, name string) (string, error) {
	read, title := fmt.Sprintf("r.URL.Query().Get(%q)", name), "Invalid query"
	if in == "path" {
		read, title = fmt.Sprintf("chi.URLParam(r, %q)", name), "Invalid path"
	}
	field := ExportName(f.Name)
	ref := ""
	if normalizer.IsNullable(f) {
		ref = "&"
	}
	var b strings.Builder
	b.WriteString("\t\tif v := " + read + "; v != \"\" {\n")
	switch p, ok := plainParamParsers[f.Type]; {
	case ok:
		b.WriteString("\t\t\tif " + p.value + ", err := " + p.parse + "; err == nil {\n")
		b.WriteString("\t\t\t\t" + target + "." + field + " = " + ref + p.value + "\n")
		b.WriteString("\t\t\t} else {\n")
		b.WriteString(fmt.Sprintf("\t\t\t\terrors.WriteError(w, r, errors.NewValidationError(%q, map[string]string{%q: %q}))\n", title, name, p.problem))
		b.WriteString("\t\t\t\treturn\n")
		b.WriteString("\t\t\t}\n")
	case f.Type == "string" || f.Type == "any":
		b.WriteString("\t\t\t" + target + "." + field + " = " + ref + "v\n")
	case in == "path":
		return "", fmt.Errorf("%spath parameter {%s} is field %s of type %s: a path carries text or a scalar (string, int, int64, float64, bool, time.Time)", sourcePrefix(f), name, f.Name, f.Type)
	default:
		return "", fmt.Errorf("%sGET input %s is %s, which a query parameter without @query cannot carry: a list of strings reads with @query(), anything else goes in the body of a POST", sourcePrefix(f), f.Name, f.Type)
	}
	b.WriteString("\t\t}")
	return b.String(), nil
}

func sourcePrefix(f normalizer.Field) string {
	if f.Source == "" {
		return ""
	}
	return f.Source + ": "
}
