package main

import (
	"bytes"
	"fmt"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// apiModuleGen describes one interface (sender/receiver) of a module for which a
// typed client and server handler interface are generated.
type apiModuleGen struct {
	Module string // e.g. "locations"
	Iface  string // "sender" or "receiver"
	Schema string // interface YAML path relative to schemas/<version>
}

// generateAPI emits the client + server handler code for every module exposing a
// sender or receiver interface (per config.json).
func generateAPI(schemasDir, pkg string, cfg *config) {
	for _, am := range cfg.apiModules() {
		ops, err := parseInterface(filepath.Join(schemasDir, am.Schema))
		if err != nil {
			fatal(err)
		}
		if len(ops) == 0 {
			continue
		}
		for i := range ops {
			ops[i].module, ops[i].iface = am.Module, am.Iface
		}
		ag := &apiGen{pkg: pkg}
		src := ag.emit(am.Module, am.Iface, ops)
		out := filepath.Join(pkg, am.Module+"_"+am.Iface+".go")
		writeGoFile(out, src)
		fmt.Printf("generated %s\n", out)
	}
}

// ---- interface parsing ----

type operation struct {
	ID         string
	Method     string // http.Method* constant expression
	StripPath  string // path with the module-prefix segment removed ("" or "/{x}/...")
	PathParams []string
	Paginated  bool
	ReqType    string // request body type ("" if none)
	RespType   string // response data type ("" if none)
	RespList   bool   // response data is a list

	// QueryParams are the non-pagination query parameters declared by the
	// operation (inline or via a $ref into a parameters.yaml).
	QueryParams []queryParam
	// Callback marks a sender-interface POST that the peer sends to a response_url
	// chosen by the other party: the client takes that URL instead of building one.
	Callback bool
	// ReqOneOf lists the variants when the request body schema is a oneOf; ReqType
	// is then the name of a generated sealed interface implemented by all of them.
	ReqOneOf []string
	// Location marks an operation whose 201 response declares a Location header:
	// the handler returns the created resource's URL and the client returns it.
	Location bool

	// iface and module are filled in by generateAPI for naming generated types.
	module, iface string
}

// queryParam is one `in: query` parameter of an operation.
type queryParam struct {
	Name     string // wire name, e.g. "response_url"
	Required bool
	Kind     string // "string", "int", "time" or "enum"
	GoType   string // Go type of the value, e.g. "string", "int", "time.Time", "TokenType"
}

// callbackOps are the operations a sender interface exposes for the receiver to
// POST an asynchronous result to a response_url the sender supplied earlier.
var callbackOps = map[string]bool{
	"senderPostCommandResult":           true,
	"senderPostChargingProfileCallback": true,
}

// paginationParams are the query parameters handled by core.PageOpts/PageReq.
var paginationParams = map[string]bool{"date_from": true, "date_to": true, "offset": true, "limit": true}

var pathParamRe = regexp.MustCompile(`\{([^}]+)\}`)

func parseInterface(path string) ([]operation, error) {
	dir := filepath.Dir(path)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if len(root.Content) == 0 {
		return nil, nil
	}
	paths := mapGet(root.Content[0], "paths")
	if paths == nil {
		return nil, nil
	}
	var ops []operation
	for i := 0; i+1 < len(paths.Content); i += 2 {
		rawPath := paths.Content[i].Value
		methods := paths.Content[i+1]
		strip := stripModulePrefix(rawPath)
		params := pathParams(rawPath)
		for j := 0; j+1 < len(methods.Content); j += 2 {
			m := strings.ToLower(methods.Content[j].Value)
			httpConst, ok := httpMethodConst(m)
			if !ok {
				continue
			}
			opNode := methods.Content[j+1]
			op := operation{
				ID:         mapGetVal(opNode, "operationId"),
				Method:     httpConst,
				StripPath:  strip,
				PathParams: params,
				Paginated:  hasPaginationParams(mapGet(opNode, "parameters")),
			}
			op.ReqType, op.ReqOneOf = reqBodyType(opNode)
			op.Callback = callbackOps[op.ID]
			op.Location = hasLocationHeader(opNode)
			qp, err := queryParams(dir, mapGet(opNode, "parameters"))
			if err != nil {
				return nil, fmt.Errorf("%s %s: %w", path, op.ID, err)
			}
			op.QueryParams = qp
			if op.ReqOneOf != nil {
				op.ReqType = strings.TrimPrefix(methodName(op.ID), "Post") + "Body"
			}
			op.RespType, op.RespList = respDataType(opNode)
			ops = append(ops, op)
		}
	}
	return ops, nil
}

func stripModulePrefix(p string) string {
	segs := strings.Split(strings.Trim(p, "/"), "/")
	if len(segs) <= 1 {
		return ""
	}
	return "/" + strings.Join(segs[1:], "/")
}

func pathParams(p string) []string {
	var out []string
	for _, m := range pathParamRe.FindAllStringSubmatch(p, -1) {
		out = append(out, m[1])
	}
	return out
}

func httpMethodConst(m string) (string, bool) {
	switch m {
	case "get":
		return "http.MethodGet", true
	case "put":
		return "http.MethodPut", true
	case "patch":
		return "http.MethodPatch", true
	case "post":
		return "http.MethodPost", true
	case "delete":
		return "http.MethodDelete", true
	}
	return "", false
}

func mapGetVal(n *yaml.Node, key string) string {
	if v := mapGet(n, key); v != nil {
		return v.Value
	}
	return ""
}

func hasPaginationParams(seq *yaml.Node) bool {
	if seq == nil {
		return false
	}
	for _, item := range seq.Content {
		ref := mapGetVal(item, "$ref")
		if strings.Contains(ref, "LimitParameter") || strings.Contains(ref, "OffsetParameter") {
			return true
		}
	}
	return false
}

// reqBodyType returns the request body type name, or for a oneOf body the
// variant names (the caller then names the sealed interface).
func reqBodyType(opNode *yaml.Node) (string, []string) {
	rb := mapGet(opNode, "requestBody")
	if rb == nil {
		return "", nil
	}
	sch := schemaOfContent(mapGet(rb, "content"))
	if sch == nil {
		return "", nil
	}
	if one := mapGet(sch, "oneOf"); one != nil {
		var names []string
		for _, v := range one.Content {
			names = append(names, refName(mapGetVal(v, "$ref")))
		}
		return "", names
	}
	return refName(mapGetVal(sch, "$ref")), nil
}

// hasLocationHeader reports whether the operation's 201 response declares a
// Location header.
func hasLocationHeader(opNode *yaml.Node) bool {
	r := mapGet(mapGet(opNode, "responses"), "201")
	return mapGet(mapGet(r, "headers"), "Location") != nil
}

// queryParams collects the non-pagination query parameters from a parameters
// sequence, following $refs into parameters.yaml files relative to dir.
func queryParams(dir string, seq *yaml.Node) ([]queryParam, error) {
	if seq == nil {
		return nil, nil
	}
	var out []queryParam
	for _, item := range seq.Content {
		node, err := resolveParam(dir, item)
		if err != nil {
			return nil, err
		}
		if mapGetVal(node, "in") != "query" {
			continue
		}
		name := mapGetVal(node, "name")
		if paginationParams[name] {
			continue
		}
		qp := queryParam{Name: name, Required: mapGetVal(node, "required") == "true"}
		sch := mapGet(node, "schema")
		if sch == nil {
			return nil, fmt.Errorf("query parameter %q has no schema", name)
		}
		switch {
		case mapGetVal(sch, "$ref") != "":
			qp.Kind, qp.GoType = "enum", refName(mapGetVal(sch, "$ref"))
		case mapGetVal(sch, "type") == "integer":
			qp.Kind, qp.GoType = "int", "int"
		case mapGetVal(sch, "type") == "string" && mapGetVal(sch, "format") == "date-time":
			qp.Kind, qp.GoType = "time", "types.DateTime"
		case mapGetVal(sch, "type") == "string":
			qp.Kind, qp.GoType = "string", "string"
		default:
			return nil, fmt.Errorf("query parameter %q: unsupported schema", name)
		}
		out = append(out, qp)
	}
	return out, nil
}

// resolveParam returns the parameter object for item, loading the referenced
// parameters.yaml when item is a $ref.
func resolveParam(dir string, item *yaml.Node) (*yaml.Node, error) {
	ref := mapGetVal(item, "$ref")
	if ref == "" {
		return item, nil
	}
	file, ptr, _ := strings.Cut(ref, "#")
	data, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parse %s: %w", file, err)
	}
	if len(root.Content) == 0 {
		return nil, fmt.Errorf("empty %s", file)
	}
	n := root.Content[0]
	for _, seg := range strings.Split(strings.Trim(ptr, "/"), "/") {
		if n = mapGet(n, seg); n == nil {
			return nil, fmt.Errorf("unresolved reference %s", ref)
		}
	}
	return n, nil
}

func schemaOfContent(content *yaml.Node) *yaml.Node {
	if content == nil {
		return nil
	}
	if aj := mapGet(content, "application/json"); aj != nil {
		return mapGet(aj, "schema")
	}
	return nil
}

func respDataType(opNode *yaml.Node) (string, bool) {
	resps := mapGet(opNode, "responses")
	if resps == nil {
		return "", false
	}
	for _, code := range []string{"200", "201"} {
		r := mapGet(resps, code)
		if r == nil || mapGetVal(r, "$ref") != "" {
			continue // missing, or a response component (no data)
		}
		sch := schemaOfContent(mapGet(r, "content"))
		if sch == nil {
			continue
		}
		allOf := mapGet(sch, "allOf")
		if allOf == nil {
			continue
		}
		for _, item := range allOf.Content {
			data := mapGet(mapGet(item, "properties"), "data")
			if data == nil {
				continue
			}
			if mapGetVal(data, "type") == "array" {
				return refName(mapGetVal(mapGet(data, "items"), "$ref")), true
			}
			if ref := mapGetVal(data, "$ref"); ref != "" {
				return refName(ref), false
			}
		}
	}
	return "", false
}

// ---- emission ----

type apiGen struct {
	pkg          string
	needsURL     bool
	needsJSON    bool
	needsStrconv bool
	needsTypes   bool
	needsSlog    bool
}

func (g *apiGen) emit(mod, iface string, ops []operation) []byte {
	clientT := pascalWord(mod) + pascalWord(iface) + "Client"
	handlerT := pascalWord(mod) + pascalWord(iface) + "Handler"
	regFn := "Register" + pascalWord(mod) + pascalWord(iface)

	// Register normalizes basePath through url.Parse, so net/url is always used.
	g.needsURL = true

	var b bytes.Buffer

	g.emitSupportTypes(&b, ops)

	fmt.Fprintf(&b, "// %s calls the %s %s interface on a peer.\n", clientT, pascalWord(mod), iface)
	fmt.Fprintf(&b, "type %s struct {\n\tc    *core.Client\n\tbase string\n}\n\n", clientT)
	fmt.Fprintf(&b, "// New%s binds a client to baseURL (the peer's %s endpoint URL).\n", clientT, mod)
	fmt.Fprintf(&b, "func New%s(c *core.Client, baseURL string) *%s {\n\treturn &%s{c: c, base: strings.TrimRight(baseURL, \"/\")}\n}\n\n", clientT, clientT, clientT)
	for _, op := range ops {
		g.emitClientMethod(&b, clientT, op)
		if op.Paginated && op.RespList && op.Method == "http.MethodGet" {
			g.emitNextMethod(&b, clientT, op)
		}
	}

	fmt.Fprintf(&b, "// %s handles inbound %s %s requests.\n", handlerT, pascalWord(mod), iface)
	fmt.Fprintf(&b, "type %s interface {\n", handlerT)
	for _, op := range ops {
		if op.Location {
			fmt.Fprintf(&b, "\t// %s returns the URL of the created resource; the server answers 201 with it as\n\t// the Location header. An empty URL is a handler bug and is answered with a 3000 error.\n", methodName(op.ID))
		}
		fmt.Fprintf(&b, "\t%s\n", g.handlerSig(op))
	}
	b.WriteString("}\n\n")

	fmt.Fprintf(&b, "// %s registers h's routes on mux under basePath (the module mount path).\n", regFn)
	fmt.Fprintf(&b, "func %s(mux *core.Mux, basePath string, h %s) {\n", regFn, handlerT)
	b.WriteString("\t// basePath may be a full URL or a path; routes use its path.\n")
	b.WriteString("\tbu, _ := url.Parse(basePath)\n")
	b.WriteString("\tbase := strings.TrimRight(bu.Path, \"/\")\n")
	for _, op := range ops {
		g.emitRoute(&b, op)
	}
	b.WriteString("}\n")

	var hdr bytes.Buffer
	hdr.WriteString("// Code generated by gocpi codegen. DO NOT EDIT.\n\n")
	fmt.Fprintf(&hdr, "package %s\n\n", g.pkg)
	hdr.WriteString("import (\n\t\"context\"\n")
	if g.needsJSON {
		hdr.WriteString("\t\"encoding/json\"\n")
	}
	if g.needsSlog {
		hdr.WriteString("\t\"log/slog\"\n")
	}
	hdr.WriteString("\t\"net/http\"\n")
	if g.needsURL {
		hdr.WriteString("\t\"net/url\"\n")
	}
	if g.needsStrconv {
		hdr.WriteString("\t\"strconv\"\n")
	}
	hdr.WriteString("\t\"strings\"\n")
	hdr.WriteString("\n")
	hdr.WriteString("\t\"github.com/shiv3/gocpi/core\"\n")
	hdr.WriteString("\t\"github.com/shiv3/gocpi/core/status\"\n")
	if g.needsTypes {
		hdr.WriteString("\t\"github.com/shiv3/gocpi/core/types\"\n")
	}
	hdr.WriteString(")\n\n")
	return append(hdr.Bytes(), b.Bytes()...)
}

func (g *apiGen) emitClientMethod(b *bytes.Buffer, clientT string, op operation) {
	name := methodName(op.ID)
	if op.Callback {
		fmt.Fprintf(b, "// %s POSTs the result to responseURL, the URL the peer supplied for the asynchronous\n// response; it is used as given and not derived from the client's base URL.\n", name)
	}
	if op.Location {
		fmt.Fprintf(b, "// %s returns the Location header of the 201 response (the URL of the created\n// resource); it is empty when the peer did not send one.\n", name)
	}
	fmt.Fprintf(b, "func (x *%s) %s(%s) %s {\n", clientT, name, g.clientArgs(op), g.clientRet(op))
	if op.Callback {
		b.WriteString("\tu := responseURL\n")
	} else {
		g.emitURLBuild(b, op)
	}
	if op.Paginated && len(op.QueryParams) == 0 {
		b.WriteString("\tif q := p.Query().Encode(); q != \"\" {\n\t\tu += \"?\" + q\n\t}\n")
	} else if len(op.QueryParams) > 0 {
		if op.Paginated {
			b.WriteString("\tq := p.Query()\n")
		} else {
			b.WriteString("\tq := url.Values{}\n")
		}
		for _, qp := range op.QueryParams {
			if qp.Required {
				fmt.Fprintf(b, "\tq.Set(%q, %s)\n", qp.Name, g.formatQuery(qp, g.paramVar(qp)))
				continue
			}
			fmt.Fprintf(b, "\tif opts.%s != nil {\n\t\tq.Set(%q, %s)\n\t}\n", goFieldName(qp.Name), qp.Name, g.formatQuery(qp, "*opts."+goFieldName(qp.Name)))
		}
		b.WriteString("\tif enc := q.Encode(); enc != \"\" {\n\t\tu += \"?\" + enc\n\t}\n")
	}
	bodyArg := "nil"
	if op.ReqType != "" {
		bodyArg = "body"
	}
	fmt.Fprintf(b, "\tresp, err := x.c.Do(ctx, %s, u, %s)\n", op.Method, bodyArg)
	g.emitClientDecode(b, op)
	b.WriteString("}\n\n")
}

// emitClientDecode emits the response handling of a client method (after the
// Do call): decode the envelope and return the typed result.
func (g *apiGen) emitClientDecode(b *bytes.Buffer, op operation) {
	switch {
	case op.Location:
		b.WriteString("\tif err != nil {\n\t\treturn \"\", err\n\t}\n")
		b.WriteString("\tlocation := resp.Header.Get(\"Location\")\n")
		b.WriteString("\t_, err = core.Decode[any](resp)\n\tif err != nil {\n\t\treturn \"\", err\n\t}\n\treturn location, nil\n")
	case op.RespList:
		fmt.Fprintf(b, "\tif err != nil {\n\t\treturn core.Page[%s]{}, err\n\t}\n", op.RespType)
		fmt.Fprintf(b, "\tout, err := core.Decode[[]%s](resp)\n\tif err != nil {\n\t\treturn core.Page[%s]{}, err\n\t}\n", op.RespType, op.RespType)
		b.WriteString("\ttotal, limit, next := core.ParsePageHeaders(resp.Header)\n")
		fmt.Fprintf(b, "\treturn core.Page[%s]{Items: out.Data, TotalCount: total, Limit: limit, NextURL: next}, nil\n", op.RespType)
	case op.RespType != "":
		fmt.Fprintf(b, "\tif err != nil {\n\t\tvar zero %s\n\t\treturn zero, err\n\t}\n", op.RespType)
		fmt.Fprintf(b, "\tout, err := core.Decode[%s](resp)\n\treturn out.Data, err\n", op.RespType)
	default:
		b.WriteString("\tif err != nil {\n\t\treturn err\n\t}\n")
		b.WriteString("\t_, err = core.Decode[any](resp)\n\treturn err\n")
	}
}

// emitNextMethod emits Get<X>Next for a paginated GET: it follows the peer's
// Link rel="next" URL, but only when that URL is on the client's own origin, so
// the credentials token is never sent to another host.
func (g *apiGen) emitNextMethod(b *bytes.Buffer, clientT string, op operation) {
	name := methodName(op.ID) + "Next"
	fmt.Fprintf(b, "// %s fetches the next page of %s from nextURL, the NextURL of the previous\n", name, methodName(op.ID))
	b.WriteString("// page. The URL comes from the peer and is untrusted: it is resolved against the\n")
	b.WriteString("// client's base URL and rejected, without sending anything, unless it has the\n")
	b.WriteString("// same scheme and host:port (see core.ResolveSameOrigin).\n")
	fmt.Fprintf(b, "func (x *%s) %s(ctx context.Context, nextURL string) (core.Page[%s], error) {\n", clientT, name, op.RespType)
	b.WriteString("\tu, err := core.ResolveSameOrigin(x.base, nextURL)\n")
	fmt.Fprintf(b, "\tif err != nil {\n\t\treturn core.Page[%s]{}, err\n\t}\n", op.RespType)
	b.WriteString("\tresp, err := x.c.Do(ctx, http.MethodGet, u, nil)\n")
	g.emitClientDecode(b, op)
	b.WriteString("}\n\n")
}

// emitSupportTypes emits the per-operation options structs (optional query
// parameters) and the sealed interfaces for oneOf request bodies.
func (g *apiGen) emitSupportTypes(b *bytes.Buffer, ops []operation) {
	for _, op := range ops {
		if opts := g.optional(op); len(opts) > 0 {
			t := g.optsType(op)
			fmt.Fprintf(b, "// %s holds the optional query parameters of %s. A nil field is omitted.\n", t, methodName(op.ID))
			fmt.Fprintf(b, "type %s struct {\n", t)
			for _, qp := range opts {
				if qp.Kind == "time" {
					g.needsTypes = true
				}
				fmt.Fprintf(b, "\t%s *%s // query parameter %q\n", goFieldName(qp.Name), qp.GoType, qp.Name)
			}
			b.WriteString("}\n\n")
		}
		if len(op.ReqOneOf) > 0 {
			marker := "is" + op.ReqType
			fmt.Fprintf(b, "// %s is the request body of %s: any of %s.\n// On the wire they are told apart only by the response_url they answer, so the\n// handler receives the superset %s.\n", op.ReqType, methodName(op.ID), strings.Join(op.ReqOneOf, ", "), op.ReqOneOf[0])
			fmt.Fprintf(b, "type %s interface{ %s() }\n\n", op.ReqType, marker)
			for _, v := range op.ReqOneOf {
				fmt.Fprintf(b, "func (%s) %s() {}\n", v, marker)
			}
			b.WriteString("\n")
		}
	}
}

func (g *apiGen) optsType(op operation) string {
	return pascalWord(op.module) + pascalWord(op.iface) + methodName(op.ID) + "Opts"
}

func (g *apiGen) required(op operation) []queryParam {
	var out []queryParam
	for _, qp := range op.QueryParams {
		if qp.Required {
			out = append(out, qp)
		}
	}
	return out
}

func (g *apiGen) optional(op operation) []queryParam {
	var out []queryParam
	for _, qp := range op.QueryParams {
		if !qp.Required {
			out = append(out, qp)
		}
	}
	return out
}

// reservedArgs are identifiers the generated bodies already use.
var reservedArgs = map[string]bool{"ctx": true, "u": true, "q": true, "p": true, "body": true, "req": true, "opts": true, "r": true, "w": true, "h": true, "x": true, "base": true, "mux": true, "resp": true, "err": true, "data": true, "page": true, "herr": true, "qerr": true, "perr": true}

// paramVar is the Go argument name for a required query parameter.
func (g *apiGen) paramVar(qp queryParam) string {
	n := goArgName(qp.Name)
	if reservedArgs[n] || token.IsKeyword(n) {
		n += "Param"
	}
	return n
}

// formatQuery renders expr (of qp's Go type) as a query parameter string.
func (g *apiGen) formatQuery(qp queryParam, expr string) string {
	switch qp.Kind {
	case "int":
		g.needsStrconv = true
		return "strconv.Itoa(" + expr + ")"
	case "time":
		g.needsTypes = true
		return "(" + expr + ").String()"
	case "enum":
		return "string(" + expr + ")"
	}
	return expr
}

// parseQuery is the parser function expression for qp.
func (g *apiGen) parseQuery(qp queryParam) string {
	switch qp.Kind {
	case "int":
		g.needsStrconv = true
		return "strconv.Atoi"
	case "time":
		return "types.ParseDateTime"
	case "enum":
		return fmt.Sprintf("func(s string) (%[1]s, error) { return %[1]s(s), nil }", qp.GoType)
	}
	return "core.ParseString"
}

func (g *apiGen) clientArgs(op operation) string {
	parts := []string{"ctx context.Context"}
	if op.Callback {
		parts = append(parts, "responseURL string")
	}
	for _, p := range op.PathParams {
		parts = append(parts, goArgName(p)+" string")
	}
	for _, qp := range g.required(op) {
		parts = append(parts, g.paramVar(qp)+" "+qp.GoType)
	}
	if op.Paginated {
		parts = append(parts, "p core.PageOpts")
	}
	if op.ReqType != "" {
		parts = append(parts, "body "+op.ReqType)
	}
	if len(g.optional(op)) > 0 {
		parts = append(parts, "opts "+g.optsType(op))
	}
	return strings.Join(parts, ", ")
}

func (g *apiGen) clientRet(op operation) string {
	switch {
	case op.Location:
		return "(string, error)"
	case op.RespList:
		return "(core.Page[" + op.RespType + "], error)"
	case op.RespType != "":
		return "(" + op.RespType + ", error)"
	default:
		return "error"
	}
}

func (g *apiGen) emitURLBuild(b *bytes.Buffer, op operation) {
	if op.StripPath == "" {
		b.WriteString("\tu := x.base\n")
		return
	}
	expr := "x.base"
	for _, s := range strings.Split(strings.Trim(op.StripPath, "/"), "/") {
		if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
			g.needsURL = true
			expr += ` + "/" + url.PathEscape(` + goArgName(s[1:len(s)-1]) + ")"
		} else {
			expr += ` + "/" + ` + fmt.Sprintf("%q", s)
		}
	}
	fmt.Fprintf(b, "\tu := %s\n", expr)
}

func (g *apiGen) handlerSig(op operation) string {
	parts := []string{"ctx context.Context"}
	for _, p := range op.PathParams {
		parts = append(parts, goArgName(p)+" string")
	}
	for _, qp := range g.required(op) {
		parts = append(parts, g.paramVar(qp)+" "+qp.GoType)
	}
	if op.Paginated {
		parts = append(parts, "req core.PageReq")
	}
	if op.ReqType != "" {
		parts = append(parts, "body "+g.handlerBodyType(op))
	}
	if len(g.optional(op)) > 0 {
		parts = append(parts, "opts "+g.optsType(op))
	}
	var ret string
	switch {
	case op.Location:
		ret = "(location string, herr *status.Error)"
	case op.RespList:
		ret = "(core.Page[" + op.RespType + "], *status.Error)"
	case op.RespType != "":
		ret = "(" + op.RespType + ", *status.Error)"
	default:
		ret = "*status.Error"
	}
	return fmt.Sprintf("%s(%s) %s", methodName(op.ID), strings.Join(parts, ", "), ret)
}

func (g *apiGen) emitRoute(b *bytes.Buffer, op operation) {
	name := methodName(op.ID)
	pattern := "base"
	if op.StripPath != "" {
		pattern = "base + " + fmt.Sprintf("%q", op.StripPath)
	}
	if op.Callback {
		// The sender picks the response_url, so it may carry an identifier
		// after the fixed route: serve the same handler on a wildcard tail and
		// hand the tail to the handler through the context.
		fmt.Fprintf(b, "\tcallback := func(w http.ResponseWriter, r *http.Request) {\n")
	} else {
		fmt.Fprintf(b, "\tmux.Handle(%s, %s, func(w http.ResponseWriter, r *http.Request) {\n", op.Method, pattern)
	}

	ctxExpr := "r.Context()"
	if op.Callback {
		ctxExpr = "core.ContextWithCallbackTail(r.Context(), r.PathValue(\"callback_tail\"))"
	}
	callArgs := []string{ctxExpr}
	for _, p := range op.PathParams {
		callArgs = append(callArgs, fmt.Sprintf("r.PathValue(%q)", p))
	}
	if len(op.QueryParams) > 0 {
		b.WriteString("\t\tq := r.URL.Query()\n")
	}
	for _, qp := range g.required(op) {
		v := g.paramVar(qp)
		fmt.Fprintf(b, "\t\t%s, qerr := core.RequiredQuery(q, %q, %s)\n", v, qp.Name, g.parseQuery(qp))
		b.WriteString("\t\tif qerr != nil {\n\t\t\t_ = core.WriteError(w, qerr)\n\t\t\treturn\n\t\t}\n")
		callArgs = append(callArgs, v)
	}
	if op.Paginated {
		b.WriteString("\t\treq, perr := core.ParsePageReq(r.URL.Query())\n")
		b.WriteString("\t\tif perr != nil {\n\t\t\t_ = core.WriteError(w, status.GenericClient(perr.Error()))\n\t\t\treturn\n\t\t}\n")
		callArgs = append(callArgs, "req")
	}
	if op.ReqType != "" {
		g.needsJSON = true
		fmt.Fprintf(b, "\t\tvar body %s\n", g.handlerBodyType(op))
		b.WriteString("\t\tif err := json.NewDecoder(r.Body).Decode(&body); err != nil {\n\t\t\t_ = core.WriteError(w, status.GenericClient(\"invalid request body\"))\n\t\t\treturn\n\t\t}\n")
		callArgs = append(callArgs, "body")
	}
	if opt := g.optional(op); len(opt) > 0 {
		fmt.Fprintf(b, "\t\tvar opts %s\n", g.optsType(op))
		for _, qp := range opt {
			f := goFieldName(qp.Name)
			fmt.Fprintf(b, "\t\tv%s, qerr := core.OptionalQuery(q, %q, %s)\n", f, qp.Name, g.parseQuery(qp))
			b.WriteString("\t\tif qerr != nil {\n\t\t\t_ = core.WriteError(w, qerr)\n\t\t\treturn\n\t\t}\n")
			fmt.Fprintf(b, "\t\topts.%s = v%s\n", f, f)
		}
		callArgs = append(callArgs, "opts")
	}
	call := fmt.Sprintf("h.%s(%s)", name, strings.Join(callArgs, ", "))

	switch {
	case op.Location:
		g.needsSlog = true
		fmt.Fprintf(b, "\t\tlocation, herr := %s\n", call)
		b.WriteString("\t\tif herr != nil {\n\t\t\t_ = core.WriteError(w, herr)\n\t\t\treturn\n\t\t}\n")
		b.WriteString("\t\tif location == \"\" {\n")
		fmt.Fprintf(b, "\t\t\tslog.Error(\"gocpi: handler %s returned an empty Location; the spec requires the URL of the created resource\")\n", name)
		b.WriteString("\t\t\t_ = core.WriteError(w, status.GenericServer(\"created resource has no Location\"))\n\t\t\treturn\n\t\t}\n")
		b.WriteString("\t\tw.Header().Set(\"Location\", location)\n")
		b.WriteString("\t\t_ = core.WriteResponse(w, http.StatusCreated, struct{}{}, status.Success, \"\")\n")
	case op.RespList:
		g.needsStrconv = true
		fmt.Fprintf(b, "\t\tpage, herr := %s\n", call)
		b.WriteString("\t\tif herr != nil {\n\t\t\t_ = core.WriteError(w, herr)\n\t\t\treturn\n\t\t}\n")
		b.WriteString("\t\tw.Header().Set(\"X-Total-Count\", strconv.Itoa(page.TotalCount))\n")
		b.WriteString("\t\tif page.Limit > 0 {\n\t\t\tw.Header().Set(\"X-Limit\", strconv.Itoa(page.Limit))\n\t\t}\n")
		b.WriteString("\t\tif page.NextURL != \"\" {\n\t\t\tw.Header().Set(\"Link\", \"<\"+page.NextURL+\">; rel=\\\"next\\\"\")\n\t\t}\n")
		b.WriteString("\t\t_ = core.WriteResponse(w, http.StatusOK, core.EmptyIfNil(page.Items), status.Success, \"\")\n")
	case op.RespType != "":
		fmt.Fprintf(b, "\t\tdata, herr := %s\n", call)
		b.WriteString("\t\tif herr != nil {\n\t\t\t_ = core.WriteError(w, herr)\n\t\t\treturn\n\t\t}\n")
		b.WriteString("\t\t_ = core.WriteResponse(w, http.StatusOK, data, status.Success, \"\")\n")
	default:
		fmt.Fprintf(b, "\t\tif herr := %s; herr != nil {\n\t\t\t_ = core.WriteError(w, herr)\n\t\t\treturn\n\t\t}\n", call)
		b.WriteString("\t\t_ = core.WriteResponse(w, http.StatusOK, struct{}{}, status.Success, \"\")\n")
	}
	if op.Callback {
		b.WriteString("\t}\n")
		fmt.Fprintf(b, "\tmux.Handle(%s, %s, callback)\n", op.Method, pattern)
		fmt.Fprintf(b, "\tmux.Handle(%s, %s+%q, callback)\n", op.Method, pattern, "/{callback_tail...}")
		return
	}
	b.WriteString("\t})\n")
}

// handlerBodyType is the Go type a handler receives for the request body: the
// declared type, or for a oneOf the first (superset) variant.
func (g *apiGen) handlerBodyType(op operation) string {
	if len(op.ReqOneOf) > 0 {
		return op.ReqOneOf[0]
	}
	return op.ReqType
}

// methodName turns an operationId like "senderGetLocations" into "GetLocations".
func methodName(opID string) string {
	n := opID
	low := strings.ToLower(n)
	for _, pre := range []string{"sender", "receiver"} {
		if strings.HasPrefix(low, pre) {
			n = n[len(pre):]
			break
		}
	}
	if n == "" {
		return "Do"
	}
	return strings.ToUpper(n[:1]) + n[1:]
}

// goArgName turns a snake_case path param into a camelCase Go argument name.
func goArgName(snake string) string {
	f := goFieldName(snake)
	if f == "" {
		return "arg"
	}
	return strings.ToLower(f[:1]) + f[1:]
}
