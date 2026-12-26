package main

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestWorkflow(t *testing.T) {
	a, err := openApp(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	now := int64(1700000000)
	a.now = func() int64 { return now }
	var code string
	a.sendCode = func(email, otp string) error { code = otp; return nil }
	h := a.routes()
	call := func(method, path, token, body string, status int, origin ...string) any {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if len(origin) > 0 {
			r.Header.Set("Origin", origin[0])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Errorf("%s %s: got %d, want %d: %s", method, path, w.Code, status, w.Body.String())
			return nil
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Error("missing cache control")
		}
		var result any
		if status != 204 {
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Error(err)
			}
		}
		return result
	}
	// Original hashlib.scrypt output for a zero-filled 16-byte salt.
	legacy := "00000000000000000000000000000000:5f4d3097ee9350880e77c5e14eaf321c540fab2868308a86c7902935cfe76d93eb16b1899c7cc73a3cf6f5818114541a53fcc39acdbfc828bd90e8b2eae4f26a"
	_, err = a.db.Exec("INSERT INTO users(name,email,password,role) VALUES('Admin','admin@example.org',?,'admin')", legacy)
	if err != nil {
		t.Fatal(err)
	}
	type obj = map[string]any
	login := `{"email":"admin@example.org","password":"for-testing-only"}`
	call("OPTIONS", "/login", "", "", 204, a.origins["student"])
	call("POST", "/login", "", login, 403, a.origins["student"])
	admin := call("POST", "/login", "", login, 200, a.origins["admin"]).(obj)["token"].(string)
	reg := `{"name":"Sam","email":"sam@example.org","password":"for-testing-only"}`
	call("POST", "/register", "", strings.Replace(reg, "}", `,"role":"admin"}`, 1), 422)
	signup := func(email string) string {
		body := strings.Replace(reg, "sam@", email+"@", 1)
		creds := strings.Replace(body, `"name":"Sam",`, "", 1)
		result := call("POST", "/register", "", body, 202).(obj)
		if result["token"] != nil || len(code) != 6 {
			t.Fatal("unexpected signup response")
		}
		call("POST", "/login", "", creds, 401)
		call("POST", "/register", "", body, 429)
		verify := `{"challenge":"` + result["challenge"].(string) + `","code":"` + code + `"}`
		call("POST", "/register/verify", "", strings.Replace(verify, code, "xxxxxx", 1), 422)
		call("POST", "/register/verify", "", verify, 201)
		call("POST", "/register/verify", "", verify, 422)
		return call("POST", "/login", "", creds, 200).(obj)["token"].(string)
	}
	student := signup("sam")
	other := signup("other")
	call("GET", "/attempts", admin, "", 403)
	call("GET", "/admin/exams", student, "", 403)
	call("GET", "/admin/students", "", "", 401)
	call("GET", "/me", student, "", 403, a.origins["admin"])
	draft := `{"title":"Test","subject":"Math","minutes":1,"published":false,"questions":[{"prompt":"1+1","choices":["2","3","4","5"],"correct":0,"explanation":"Two"}]}`
	call("POST", "/admin/exams", admin, strings.Replace(draft, `"3"`, `"2"`, 1), 422)
	call("POST", "/admin/exams", admin, draft, 201)
	if len(call("GET", "/exams", "", "", 200).([]any)) != 0 {
		t.Fatal("draft visible")
	}
	startURL := "/exams/1/start"
	call("POST", startURL, student, "", 404)
	edit := strings.Replace(draft, "false", `true,"revision":1`, 1)
	call("PUT", "/admin/exams/1", admin, edit, 200)
	call("PUT", "/admin/exams/1", admin, edit, 409)
	if call("GET", "/exams", "", "", 200).([]any)[0].(obj)["questions"] != nil {
		t.Fatal("catalog leak")
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			result := call("POST", startURL, student, "", 200)
			if result == nil {
				return
			}
			item := result.(obj)
			if item["id"] != float64(1) || len(item["questions"].([]any)[0].(obj)) != 2 {
				t.Error(item)
			}
		})
	}
	wg.Wait()
	path := "/attempts/1"
	call("GET", path, other, "", 404)
	call("PUT", path, student, `{"answers":[4],"submit":true}`, 422)
	call("PUT", path, student, `{"answers":[0],"submit":false}`, 200)
	if call("POST", startURL, student, "", 200).(obj)["answered"] != float64(1) {
		t.Fatal("lost save")
	}
	edit = strings.NewReplacer(`"revision":1`, `"revision":2`, `"correct":0`, `"correct":1`, "Test", "Changed").Replace(edit)
	call("PUT", "/admin/exams/1", admin, edit, 200)
	item := call("PUT", path, student, `{"answers":[0],"submit":true}`, 200).(obj)
	if item["correct"] != float64(1) || item["title"] != "Test" || item["questions"].([]any)[0].(obj)["explanation"] != "Two" {
		t.Fatal(item)
	}
	call("POST", startURL, student, "", 200)
	call("DELETE", "/admin/exams/1?revision=3", admin, "", 200)
	now += 60
	late := call("PUT", "/attempts/2", student, `{"answers":[1],"submit":true}`, 200).(obj)
	if late["correct"] != float64(0) || late["answered"] != float64(0) {
		t.Fatal(late)
	}
	if len(call("GET", "/admin/attempts", admin, "", 200).([]any)) != 2 || len(call("GET", "/attempts", other, "", 200).([]any)) != 0 {
		t.Fatal("history")
	}
	call("PUT", "/admin/students/2?active=false", admin, "", 200)
	call("PUT", "/admin/students/2?active=true", admin, "", 200)
	call("GET", "/me", student, "", 401)
	call("PUT", "/password", other, `{"current":"for-testing-only","password":"another-test-only"}`, 200)
	call("GET", "/me", other, "", 401)
	now += 86400
	call("GET", "/me", admin, "", 401)
}

func TestSignupLimits(t *testing.T) {
	a, err := openApp(filepath.Join(t.TempDir(), "signup.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	now := int64(10000)
	a.now = func() int64 { return now }
	var code string
	a.sendCode = func(_, otp string) error { code = otp; return nil }
	h := a.routes()
	post := func(path, body string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(body)))
		if w.Code != status {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		var result struct{ Challenge string }
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Challenge
	}
	const body = `{"name":"Test","email":"test@example.org","password":"testing-only-123"}`
	verify := func(key, otp string) { post("/register/verify", `{"challenge":"`+key+`","code":"`+otp+`"}`, 422) }
	key := post("/register", body, 202)
	for range 5 {
		verify(key, "xxxxxx")
	}
	verify(key, code)
	now += 60
	key = post("/register", body, 202)
	now += 600
	verify(key, code)
}
