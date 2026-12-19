package v1

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const recoverySpecURL = "https://recovery.test/openapi.json"

func recoverySpec(t *testing.T) map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	New(testDependencies(&fakeUsers{}, &fakeJobs{})).ServeHTTP(w, httptest.NewRequest("GET", "/openapi.json", nil))
	if w.Code != 200 || w.Header().Get("X-FreeFSM-Session-Epoch") != "" {
		t.Fatalf("public specification: %d %v", w.Code, w.Header())
	}
	var doc map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func recoveryObject(t *testing.T, doc map[string]any, pointer string) map[string]any {
	t.Helper()
	value := doc
	for _, part := range strings.Split(strings.TrimPrefix(pointer, "#/"), "/") {
		value, _ = value[strings.ReplaceAll(part, "~1", "/")].(map[string]any)
		if value == nil {
			t.Fatalf("missing object at %s", pointer)
		}
	}
	return value
}

func TestRecoveryEpochContract(t *testing.T) {
	doc := recoverySpec(t)
	const epoch = "X-FreeFSM-Session-Epoch"
	param := recoveryObject(t, doc, "#/components/parameters/SessionEpoch")
	if param["name"] != epoch || param["in"] != "header" || param["required"] == true || param["schema"].(map[string]any)["format"] != "uuid" {
		t.Fatal("expected an optional UUID session epoch request header")
	}
	for path, raw := range doc["paths"].(map[string]any) {
		item := raw.(map[string]any)
		if ref, ok := item["$ref"].(string); ok {
			if _, conflict := item["parameters"]; conflict {
				t.Errorf("%s overrides referenced path parameters", path)
			}
			item = recoveryObject(t, doc, ref)
		}
		for _, method := range []string{"get", "post", "delete", "patch", "put"} {
			op, ok := item[method].(map[string]any)
			if !ok {
				continue
			}
			private := path != "/" && !strings.HasPrefix(path, "/pairings") && !(path == "/session" && method == "post")
			count := 0
			for _, obj := range []map[string]any{item, op} {
				params, _ := obj["parameters"].([]any)
				for _, param := range params {
					if param.(map[string]any)["$ref"] == "#/components/parameters/SessionEpoch" {
						count++
					}
				}
			}
			if private && count != 1 || !private && count != 0 {
				t.Errorf("%s %s: %d epoch parameters", method, path, count)
			}
			responses := op["responses"].(map[string]any)
			if private && responses["401"] == nil {
				t.Errorf("%s %s: missing recovery 401", method, path)
			}
			for status, raw := range responses {
				response := raw.(map[string]any)
				if ref, ok := response["$ref"].(string); ok {
					response = recoveryObject(t, doc, ref)
				}
				headers, _ := response["headers"].(map[string]any)
				header, present := headers[epoch].(map[string]any)
				if present != (private && status != "401") {
					t.Errorf("%s %s %s: epoch header present=%v", method, path, status, present)
				}
				if present {
					if ref, ok := header["$ref"].(string); ok {
						header = recoveryObject(t, doc, ref)
					}
					required := strings.HasPrefix(status, "2") || status == "304"
					if header["schema"].(map[string]any)["format"] != "uuid" || (header["required"] == true) != required {
						t.Errorf("%s %s %s: invalid epoch contract", method, path, status)
					}
				}
			}
		}
	}
}

func recoverySchema(t *testing.T, pointer string) *jsonschema.Schema {
	t.Helper()
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	if err := c.AddResource(recoverySpecURL, recoverySpec(t)); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile(recoverySpecURL + pointer)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRecoveryDenialContract(t *testing.T) {
	doc := recoverySpec(t)
	ref := recoveryObject(t, doc, "#/paths/~1session/delete/responses/401")["$ref"].(string)
	denial := recoverySchema(t, ref+"/content/application~1json/schema")
	general := recoverySchema(t, "#/components/schemas/ErrorEnvelope")
	for _, tc := range []struct {
		status            int
		code, disposition string
		valid             bool
	}{
		{401, "instance_restored", "locked_review", true},
		{401, "unauthorized", "purge", true},
		{401, "instance_restored", "purge", false},
		{401, "unauthorized", "locked_review", false},
		{401, "unauthorized", "review", false},
		{403, "instance_restored", "locked_review", false},
		{403, "forbidden", "locked_review", false},
		{403, "forbidden", "review", true},
	} {
		body := map[string]any{"error": map[string]any{
			"status": tc.status, "code": tc.code, "recovery_disposition": tc.disposition,
			"message": "denied", "request_id": "ae35f4d2-c889-4864-a9a2-fbae99b253bc", "details": map[string]any{},
		}}
		if (general.Validate(body) == nil) != tc.valid || (denial.Validate(body) == nil) != (tc.valid && tc.status == 401) {
			t.Errorf("unexpected denial validation: %+v", tc)
		}
	}
}

func TestRecoveryLeaseContract(t *testing.T) {
	issue := recoverySchema(t, "#/paths/~1offline~1lease/post/responses/200/content/application~1json/schema")
	lookup := recoverySchema(t, "#/paths/~1offline-authorization-operations~1{operation}/get/responses/200/content/application~1json/schema")
	data := map[string]any{
		"operation_id": "a934c0bf-38ac-42e7-96ec-18a6bf49d033", "code": "accepted", "accepted_at": "2026-04-10T12:00:00Z",
		"id": "84950012-183c-4be6-ab69-9838f33855fc", "user_id": "7", "epoch": "ce362a06-766a-44e3-a472-d69bda07fdf6",
		"issued_at": "2026-04-10T12:00:00Z", "expires_at": "2026-04-11T12:00:00Z",
	}
	body := map[string]any{"data": data}
	if lookup.Validate(body) != nil || issue.Validate(body) == nil {
		t.Fatal("unbound historical receipt must be readable but not valid for new issuance")
	}
	data["account_binding"] = strings.Repeat("ab", 32)
	if lookup.Validate(body) != nil || issue.Validate(body) != nil {
		t.Fatal("bound issuance must be readable and valid")
	}
	data["account_binding"] = "7"
	if lookup.Validate(body) == nil || issue.Validate(body) == nil {
		t.Fatal("numeric user identity cannot substitute for account binding")
	}
}
