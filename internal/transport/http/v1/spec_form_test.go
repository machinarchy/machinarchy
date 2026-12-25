package v1_test

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
)

// The ways a route can differ from the form of ADR-126 §1.
const (
	bareArray        = "the answer is a bare array, not {items, nextCursor}"
	listForm         = "the list does not answer {items, nextCursor}"
	listPaging       = "the list does not take ?cursor= and ?limit="
	unprocessable    = "it answers 422, not 400"
	noBadRequest     = "it takes a body or a query and does not answer 400"
	revisionShown    = "the resource shows its revision under another name than revision"
	revisionName     = "the expected revision has another name than expectedRevision"
	revisionMissing  = "the resource has a revision, and the route does not require expectedRevision"
	revisionConflict = "it takes expectedRevision and does not answer 409"
	deleteAnswer     = "the deletion does not answer 204 without a body"
	deleteNotFound   = "the deletion does not answer 404"
	createdAnswer    = "it adds to a list and answers neither 201 nor 202"
	createdBody      = "it answers 201 without the resource"
	acceptedAnswer   = "it answers 202 without the record or without Location"
)

// oldForm lists the routes that differed when ADR-126 was accepted. They change
// together for 1.0 (§3). The list may only get shorter: give a new route the
// form of §1 instead of adding it here, and only ever lower oldFormRoutes.
const oldFormRoutes = 62

var oldForm = map[string][]string{
	"DELETE /api/v1/agents/signing-keys/next":                       {deleteAnswer, deleteNotFound},
	"DELETE /api/v1/environments/{id}":                              {deleteAnswer},
	"DELETE /api/v1/managed/access-profiles/{id}":                   {revisionMissing},
	"DELETE /api/v1/managed/config-assignments/{id}":                {revisionName},
	"DELETE /api/v1/managed/config-policies/{id}":                   {revisionName},
	"DELETE /api/v1/managed/configurations/{id}":                    {revisionName},
	"DELETE /api/v1/managed/groups/{id}":                            {revisionName},
	"DELETE /api/v1/managed/hosts/{id}":                             {revisionName},
	"DELETE /api/v1/managed/run-templates/{id}":                     {revisionMissing},
	"DELETE /api/v1/managed/schedules/{id}":                         {revisionName},
	"DELETE /api/v1/members/{id}/environments/{environmentId}/role": {deleteAnswer},
	"DELETE /api/v1/secrets/{id}":                                   {revisionMissing},
	"DELETE /api/v1/sessions":                                       {deleteAnswer, deleteNotFound},
	"DELETE /api/v1/sessions/{id}":                                  {deleteAnswer},
	"DELETE /api/v1/tokens/{id}":                                    {deleteAnswer},
	"GET /api/v1/agents":                                            {listForm, listPaging},
	"GET /api/v1/agents/enrollment-tokens":                          {listForm, listPaging},
	"GET /api/v1/agents/signing-keys":                               {listForm, listPaging},
	"GET /api/v1/audit/events":                                      {bareArray, listPaging},
	"GET /api/v1/environments":                                      {bareArray, listPaging},
	"GET /api/v1/managed/access-profiles":                           {noBadRequest},
	"GET /api/v1/managed/access-profiles/{id}":                      {revisionShown},
	"GET /api/v1/managed/compliance-packs":                          {listForm, listPaging},
	"GET /api/v1/managed/compliance-report":                         {listForm},
	"GET /api/v1/managed/config-assignments/{id}/decisions":         {bareArray, listPaging},
	"GET /api/v1/managed/config-assignments/{id}/pauses":            {bareArray, listPaging},
	"GET /api/v1/managed/config-policies/{id}":                      {revisionShown},
	"GET /api/v1/managed/configurations/{id}":                       {revisionShown},
	"GET /api/v1/managed/hosts/{id}/facts/history":                  {listForm, listPaging},
	"GET /api/v1/managed/run-templates/{id}":                        {revisionShown},
	"GET /api/v1/managed/workflows/{id}":                            {revisionShown},
	"GET /api/v1/members":                                           {bareArray, listPaging},
	"GET /api/v1/members/invitations":                               {bareArray, listPaging},
	"GET /api/v1/runtime-config/revisions":                          {bareArray, listPaging},
	"GET /api/v1/runtime-config/status":                             {bareArray, listPaging},
	"GET /api/v1/secrets":                                           {bareArray},
	"GET /api/v1/secrets/{id}":                                      {revisionShown},
	"GET /api/v1/secrets/{id}/versions":                             {bareArray, listPaging},
	"GET /api/v1/sessions":                                          {listForm, listPaging},
	"GET /api/v1/tokens":                                            {bareArray, listPaging},
	"PATCH /api/v1/managed/hosts/{id}/labels":                       {revisionName},
	"POST /api/v1/managed/config-assignments/{id}/approval":         {revisionName},
	"POST /api/v1/managed/config-assignments/{id}/promote":          {revisionName},
	"POST /api/v1/managed/config-assignments/{id}/rollback":         {revisionName},
	"POST /api/v1/managed/hosts":                                    {unprocessable},
	"POST /api/v1/managed/hosts/{id}/trust":                         {revisionName},
	"POST /api/v1/managed/operations/{id}/approve":                  {revisionMissing},
	"POST /api/v1/managed/operations/{id}/cancel":                   {revisionMissing},
	"POST /api/v1/managed/operations/{id}/reject":                   {revisionMissing},
	"POST /api/v1/managed/workflow-runs/{id}/abort":                 {revisionMissing},
	"POST /api/v1/managed/workflow-runs/{id}/approve":               {revisionMissing},
	"POST /api/v1/managed/workflow-runs/{id}/pause":                 {revisionMissing},
	"POST /api/v1/managed/workflow-runs/{id}/reject":                {revisionMissing},
	"POST /api/v1/managed/workflow-runs/{id}/resume":                {revisionMissing},
	"POST /api/v1/managed/workflows/{id}/versions":                  {revisionName},
	"POST /api/v1/members/invitations":                              {acceptedAnswer},
	"POST /api/v1/runtime-config/rollback":                          {unprocessable},
	"POST /api/v1/runtime-config/validate":                          {unprocessable},
	"POST /api/v1/secrets/{id}/rotate":                              {revisionName},
	"PUT /api/v1/managed/config-assignments/{id}":                   {revisionName},
	"PUT /api/v1/managed/hosts/{id}":                                {unprocessable, revisionName},
	"PUT /api/v1/runtime-config":                                    {unprocessable},
}

type formSchema struct {
	Ref        string                `json:"$ref"`
	Type       string                `json:"type"`
	AllOf      []formSchema          `json:"allOf"`
	Properties map[string]formSchema `json:"properties"`
}

type formOperation struct {
	Parameters []struct {
		Name     string     `json:"name"`
		In       string     `json:"in"`
		Required bool       `json:"required"`
		Schema   formSchema `json:"schema"`
	} `json:"parameters"`
	Responses map[string]struct {
		Schema  *formSchema    `json:"schema"`
		Headers map[string]any `json:"headers"`
	} `json:"responses"`
}

type formSpec struct {
	Paths       map[string]map[string]formOperation `json:"paths"`
	Definitions map[string]formSchema               `json:"definitions"`
}

// resolve follows $ref and joins the parts of allOf.
func (s formSpec) resolve(schema formSchema) formSchema {
	for schema.Ref != "" {
		schema = s.Definitions[strings.TrimPrefix(schema.Ref, "#/definitions/")]
	}
	if len(schema.AllOf) == 0 {
		return schema
	}
	joined := formSchema{Type: "object", Properties: maps.Clone(schema.Properties)}
	if joined.Properties == nil {
		joined.Properties = map[string]formSchema{}
	}
	for _, part := range schema.AllOf {
		part = s.resolve(part)
		maps.Copy(joined.Properties, part.Properties)
	}
	return joined
}

// answer returns the schema of a response; ok is false when it has no body.
func (s formSpec) answer(op formOperation, code string) (schema formSchema, ok bool) {
	response := op.Responses[code]
	if response.Schema == nil {
		return formSchema{}, false
	}
	return s.resolve(*response.Schema), true
}

// isList says whether a GET answers a list, under whatever name: a bare array,
// an object with items or nextCursor, or one that holds nothing but an array.
func (s formSpec) isList(get formOperation) bool {
	schema, _ := s.answer(get, "200")
	if _, ok := schema.Properties["items"]; ok || schema.Type == "array" {
		return true
	}
	if _, ok := schema.Properties["nextCursor"]; ok {
		return true
	}
	if len(schema.Properties) == 1 {
		for _, only := range schema.Properties {
			return s.resolve(only).Type == "array"
		}
	}
	return false
}

// otherRevisionNames are the names old resources show their revision under.
var otherRevisionNames = []string{
	"currentRevision", "latestRevision", "currentVersion", "latestVersion", "resourceVersion", "generation",
}

// revisionOf says whether the resource shows a revision, and whether under the
// right name. Hosts have it in metadata.
func (s formSpec) revisionOf(get formOperation) (has, rightName bool) {
	schema, _ := s.answer(get, "200")
	for _, properties := range []map[string]formSchema{schema.Properties, s.resolve(schema.Properties["metadata"]).Properties} {
		if _, ok := properties["revision"]; ok {
			return true, true
		}
		for _, name := range otherRevisionNames {
			if _, ok := properties[name]; ok {
				has = true
			}
		}
	}
	return has, false
}

// resourcePath is the path up to the last parameter: that of the resource which
// an action belongs to.
func resourcePath(path string) string {
	return path[:strings.LastIndex(path, "}")+1]
}

// formProblems compares every API route with ADR-126 §1, as far as the
// description shows it. It does not show whether a 201 stands for work that goes
// on, what a large limit does, or which error code a 409 has.
func formProblems(spec formSpec) map[string][]string {
	problems := map[string][]string{}
	for path, operations := range spec.Paths {
		if !strings.HasPrefix(path, "/api/") {
			continue
		}
		for method, op := range operations {
			found := slices.Concat(spec.answerProblems(path, method, op), spec.revisionProblems(path, method, op))
			if len(found) > 0 {
				slices.Sort(found)
				problems[strings.ToUpper(method)+" "+path] = found
			}
		}
	}
	return problems
}

func (s formSpec) answerProblems(path, method string, op formOperation) (found []string) {
	report := func(wrong bool, problem string) {
		if wrong {
			found = append(found, problem)
		}
	}
	answers := func(code string) bool { _, ok := op.Responses[code]; return ok }
	query := map[string]bool{}
	input := false
	for _, parameter := range op.Parameters {
		query[parameter.Name] = parameter.In == "query"
		input = input || parameter.In == "query" || parameter.In == "body"
	}
	report(answers("422"), unprocessable)
	report(input && !answers("400"), noBadRequest)

	created, hasCreated := s.answer(op, "201")
	_, hasAccepted := s.answer(op, "202")
	report(answers("201") && !hasCreated, createdBody)
	report(answers("202") && (!hasAccepted || op.Responses["202"].Headers["Location"] == nil), acceptedAnswer)

	switch method {
	case "get":
		if !s.isList(op) {
			break
		}
		schema, _ := s.answer(op, "200")
		_, items := schema.Properties["items"]
		_, next := schema.Properties["nextCursor"]
		report(schema.Type == "array", bareArray)
		report(schema.Type != "array" && (!items || !next), listForm)
		report(!query["cursor"] || !query["limit"], listPaging)
	case "delete":
		_, body := s.answer(op, "204")
		report(!answers("204") || body || answers("200") || answers("202"), deleteAnswer)
		report(!answers("404"), deleteNotFound)
	case "post":
		report(s.isList(s.Paths[path]["get"]) && !answers("201") && !answers("202"), createdAnswer)
		report(created.Type == "array", bareArray)
	}
	return found
}

func (s formSpec) revisionProblems(path, method string, op formOperation) (found []string) {
	resource := s.Paths[path]["get"]
	if method == "post" {
		resource = s.Paths[resourcePath(path)]["get"]
	}
	has, rightName := s.revisionOf(resource)
	if method == "get" {
		if has && !rightName && !s.isList(op) {
			return []string{revisionShown}
		}
		return nil
	}

	// What may name the revision that the caller expects: the fields of the body,
	// or the query of a deletion.
	names := map[string]bool{} // name: required, known for a query only
	for _, parameter := range op.Parameters {
		if parameter.In == "query" {
			names[parameter.Name] = parameter.Required
		}
		if parameter.In == "body" && method != "delete" {
			body := s.resolve(parameter.Schema)
			for name := range body.Properties {
				names[name] = false
			}
		}
	}
	_, expected := names["expectedRevision"]
	otherName := false
	for name := range names {
		wrong := name == "generation" ||
			strings.HasPrefix(name, "expected") && (strings.HasSuffix(name, "Version") || strings.HasSuffix(name, "Generation"))
		// A new resource or a run may name the revision of something else.
		wrong = wrong || method != "post" && !expected && (name == "revision" || slices.Contains(otherRevisionNames, name))
		otherName = otherName || wrong
	}
	if otherName {
		found = append(found, revisionName)
	}

	// A POST changes the resource when it answers with it; others, such as a
	// check, start or compute something.
	changes := method != "post" || sameAnswer(resource, op)
	optional := method == "delete" && expected && !names["expectedRevision"] // the description never marks a body field as required
	if optional || has && changes && !expected && !otherName {
		found = append(found, revisionMissing)
	}
	if _, conflict := op.Responses["409"]; expected && !conflict {
		found = append(found, revisionConflict)
	}
	return found
}

// sameAnswer says whether an action answers with the resource it belongs to.
func sameAnswer(resource, action formOperation) bool {
	shown := resource.Responses["200"].Schema
	if shown == nil || shown.Ref == "" {
		return false
	}
	for _, code := range []string{"200", "201", "202"} {
		if schema := action.Responses[code].Schema; schema != nil && schema.Ref == shown.Ref {
			return true
		}
	}
	return false
}

// TestNewRoutesHaveOneForm keeps new API routes in the form of ADR-126 §1.
func TestNewRoutesHaveOneForm(t *testing.T) {
	var spec formSpec
	readSpec(t, &spec)
	if len(oldForm) != oldFormRoutes {
		t.Errorf("oldForm has %d routes, want %d: it may only get shorter", len(oldForm), oldFormRoutes)
	}
	problems := formProblems(spec)
	for _, route := range slices.Sorted(maps.Keys(problems)) {
		for _, problem := range problems[route] {
			if !slices.Contains(oldForm[route], problem) {
				t.Errorf("%s: %s (ADR-126 §1)", route, problem)
			}
		}
	}
	for _, route := range slices.Sorted(maps.Keys(oldForm)) {
		for _, problem := range oldForm[route] {
			if !slices.Contains(problems[route], problem) {
				t.Errorf("%s no longer differs; remove from oldForm: %s", route, problem)
			}
		}
	}
}

// TestFormProblemsFindsWrongRoutes adds one new route at a time to the real
// description: the right form passes, and each difference is found.
func TestFormProblemsFindsWrongRoutes(t *testing.T) {
	const (
		page     = `"200":{"schema":{"properties":{"items":{"type":"array"},"nextCursor":{"type":"string"}}}},"400":{}`
		paging   = `"parameters":[{"name":"cursor","in":"query"},{"name":"limit","in":"query"}]`
		widget   = `"get":{"responses":{"200":{"schema":{"$ref":"#/definitions/new.Widget"}}}}`
		expected = `"parameters":[{"name":"expectedRevision","in":"query","required":true}]`
	)
	body := func(field string) string {
		return `"parameters":[{"name":"request","in":"body","schema":{"properties":{"` + field + `":{"type":"integer"}}}}]`
	}
	cases := map[string]struct {
		path, operations string
		want             []string
	}{
		"right list":     {"/api/v1/widgets", `"get":{` + paging + `,"responses":{` + page + `}},"post":{"responses":{"201":{"schema":{"$ref":"#/definitions/new.Widget"}}}}`, nil},
		"right resource": {"/api/v1/widgets/{id}", widget + `,"put":{` + body("expectedRevision") + `,"responses":{"200":{},"400":{},"409":{}}},"delete":{` + expected + `,"responses":{"204":{},"400":{},"404":{},"409":{}}}`, nil},
		"right work":     {"/api/v1/widgets/{id}/polish", `"post":{"responses":{"202":{"schema":{"type":"object"},"headers":{"Location":{}}}}}`, nil},

		"bare array":           {"/api/v1/widgets", `"get":{` + paging + `,"responses":{"200":{"schema":{"type":"array"}},"400":{}}}`, []string{bareArray}},
		"list without cursor":  {"/api/v1/widgets", `"get":{` + paging + `,"responses":{"200":{"schema":{"properties":{"items":{"type":"array"}}}},"400":{}}}`, []string{listForm}},
		"list, another name":   {"/api/v1/widgets", `"get":{` + paging + `,"responses":{"200":{"schema":{"properties":{"widgets":{"type":"array"}}}},"400":{}}}`, []string{listForm}},
		"list, no parameters":  {"/api/v1/widgets", `"get":{"responses":{` + page + `}}`, []string{listPaging}},
		"422":                  {"/api/v1/widgets/check", `"post":{` + body("size") + `,"responses":{"200":{},"400":{},"422":{}}}`, []string{unprocessable}},
		"no 400":               {"/api/v1/widgets/check", `"post":{` + body("size") + `,"responses":{"200":{}}}`, []string{noBadRequest}},
		"created with 200":     {"/api/v1/widgets", `"get":{` + paging + `,"responses":{` + page + `}},"post":{"responses":{"200":{}}}`, []string{createdAnswer}},
		"created, no resource": {"/api/v1/widgets/copy", `"post":{"responses":{"201":{}}}`, []string{createdBody}},
		"work, no Location":    {"/api/v1/widgets/{id}/polish", `"post":{"responses":{"202":{"schema":{"type":"object"}}}}`, []string{acceptedAnswer}},
		"revision, other name": {"/api/v1/widgets/{id}", `"get":{"responses":{"200":{"schema":{"properties":{"id":{},"latestRevision":{}}}}}}`, []string{revisionShown}},
		"change, no revision":  {"/api/v1/widgets/{id}", widget + `,"put":{` + body("size") + `,"responses":{"200":{},"400":{}}}`, []string{revisionMissing}},
		"change, other name":   {"/api/v1/widgets/{id}", widget + `,"patch":{` + body("revision") + `,"responses":{"200":{},"400":{},"409":{}}}`, []string{revisionName}},
		"change, no 409":       {"/api/v1/widgets/{id}", widget + `,"put":{` + body("expectedRevision") + `,"responses":{"200":{},"400":{}}}`, []string{revisionConflict}},
		"new action, old host": {"/api/v1/managed/hosts/{id}/retire", `"post":{` + body("generation") + `,"responses":{"200":{},"400":{}}}`, []string{revisionName}},
		"deletion, 200":        {"/api/v1/widgets/{id}/label", `"delete":{"responses":{"200":{"schema":{"type":"object"}},"404":{}}}`, []string{deleteAnswer}},
		"deletion, no 404":     {"/api/v1/widgets/{id}/label", `"delete":{"responses":{"204":{}}}`, []string{deleteNotFound}},
		"deletion, optional":   {"/api/v1/widgets/{id}", widget + `,"delete":{"parameters":[{"name":"expectedRevision","in":"query"}],"responses":{"204":{},"400":{},"404":{},"409":{}}}`, []string{revisionMissing}},
		"deletion, no query":   {"/api/v1/widgets/{id}", widget + `,"delete":{"responses":{"204":{},"404":{}}}`, []string{revisionMissing}},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			var spec formSpec
			readSpec(t, &spec)
			spec.Definitions["new.Widget"] = formSchema{Type: "object", Properties: map[string]formSchema{"id": {}, "revision": {}}}
			var operations map[string]formOperation
			if err := json.Unmarshal([]byte("{"+test.operations+"}"), &operations); err != nil {
				t.Fatal(err)
			}
			spec.Paths[test.path] = operations
			var got []string
			for route, problems := range formProblems(spec) {
				if strings.HasSuffix(route, " "+test.path) {
					got = append(got, problems...)
				}
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("found %q, want %q", got, test.want)
			}
		})
	}
}
