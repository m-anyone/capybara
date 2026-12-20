package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/user"
	"strconv"
	"testing"
)

func TestSessionRuntimeUser(t *testing.T) {
	h := newHandler(t, &fakeRouter{})
	for _, w := range []*httptest.ResponseRecorder{
		request(h, "POST", `{"password":"wrong"}`, nil, "http://example.com"),
		request(h, "GET", "", nil, ""),
		putHostname(h, nil, newName, nil),
	} {
		if w.Code != 401 || w.Body.Len() != 0 {
			t.Fatalf("unauthorized: %d %s", w.Code, w.Body)
		}
	}

	uid := os.Geteuid()
	var name string
	if account, err := user.LookupId(strconv.Itoa(uid)); err == nil {
		name = account.Username
	}
	check := func(w *httptest.ResponseRecorder) {
		t.Helper()
		var session struct {
			User        string `json:"user"`
			RuntimeUser struct {
				UID  *int   `json:"uid"`
				Name string `json:"name"`
			} `json:"runtimeUser"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &session) != nil ||
			session.User != "root" || session.RuntimeUser.UID == nil ||
			*session.RuntimeUser.UID != uid || session.RuntimeUser.Name != name {
			t.Fatalf("session: %d %s", w.Code, w.Body)
		}
	}
	login := request(h, "POST", valid, nil, "http://example.com")
	check(login)
	c := login.Result().Cookies()[0]
	check(request(h, "GET", "", c, ""))
	check(putHostname(h, c, newName, nil))
}

func TestRuntimeUserMissingAccount(t *testing.T) {
	current := currentRuntimeUser(func(id string) (*user.User, error) {
		if id != strconv.Itoa(os.Geteuid()) {
			t.Fatalf("lookup id: %s", id)
		}
		return nil, user.UnknownUserIdError(os.Geteuid())
	})
	data, err := json.Marshal(current)
	if err != nil || string(data) != `{"uid":`+strconv.Itoa(os.Geteuid())+`}` {
		t.Fatalf("uid fallback: %s, %v", data, err)
	}
}
