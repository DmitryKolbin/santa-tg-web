package api_test

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Reveal, leave and owner routes", func() {
	It("serves the reveal flow and game ownership changes", func() {
		t := GinkgoT()
		db, err := sql.Open("sqliteshim", filepath.Join(t.TempDir(), "reveal.db"))
		Expect(err).NotTo(HaveOccurred())
		defer db.Close()
		s, err := New(db, testToken, "https://test.example", "bot", t.TempDir(), map[string]string{"a": "A"}, nil)
		Expect(err).NotTo(HaveOccurred())
		h := s.Handler()

		created := decodeResponse[map[string]any](t, requestJSON(h, 10, "POST", "/games", map[string]any{"name": "Reveal", "reveal_pairs": true}), 200)
		Expect(created).To(HaveKeyWithValue("reveal_pairs", true))
		id := int64(created["id"].(float64))
		gamePath := fmt.Sprintf("/games/%d", id)
		token := strings.Split(created["invite_url"].(string), "startapp=")[1]
		for user := int64(1); user <= 3; user++ {
			decodeResponse[any](t, requestJSON(h, user, "PUT", "/me", map[string]any{"address": "Address", "location": "a", "destinations": []string{"a"}}), 200)
			decodeResponse[any](t, requestJSON(h, user, "POST", "/invites/"+token+"/join", map[string]any{}), 200)
		}

		decodeResponse[any](t, requestJSON(h, 3, "POST", gamePath+"/leave", map[string]any{}), 200)
		decodeResponse[any](t, requestJSON(h, 3, "GET", gamePath, nil), 403)
		decodeResponse[any](t, requestJSON(h, 1, "POST", gamePath+"/owner", map[string]any{"to": 2}), 403)
		decodeResponse[any](t, requestJSON(h, 10, "POST", gamePath+"/owner", map[string]any{"to": 3}), 400)
		decodeResponse[any](t, requestJSON(h, 10, "POST", gamePath+"/owner", map[string]any{"to": 1}), 200)
		Expect(decodeResponse[map[string]any](t, requestJSON(h, 1, "GET", gamePath, nil), 200)).To(HaveKeyWithValue("is_owner", true))

		decodeResponse[any](t, requestJSON(h, 1, "POST", gamePath+"/draw", map[string]any{}), 200)
		decodeResponse[any](t, requestJSON(h, 2, "POST", gamePath+"/leave", map[string]any{}), 409)
		var key string
		Expect(db.QueryRow(`SELECT thread FROM assignments WHERE game=? AND sender=1`, id).Scan(&key)).To(Succeed())
		state := decodeResponse[map[string]any](t, requestJSON(h, 2, "POST", "/threads/"+key+"/reveal-request", map[string]any{}), 200)
		Expect(state).To(HaveKeyWithValue("reveal", "requested"))
		decodeResponse[any](t, requestJSON(h, 1, "POST", "/threads/"+key+"/reveal-request", map[string]any{}), 403)
		decodeResponse[any](t, requestJSON(h, 2, "POST", "/threads/"+key+"/reveal", map[string]any{"reveal": true}), 403)
		state = decodeResponse[map[string]any](t, requestJSON(h, 1, "POST", "/threads/"+key+"/reveal", map[string]any{"reveal": true}), 200)
		Expect(state).To(HaveKeyWithValue("reveal", "revealed"))

		found := false
		for _, item := range decodeResponse[[]map[string]any](t, requestJSON(h, 2, "GET", gamePath+"/threads", nil), 200) {
			if item["key"] == key {
				found = true
				Expect(item).To(HaveKeyWithValue("counterpart_name", "User 1"))
				Expect(item).To(HaveKeyWithValue("reveal", "revealed"))
			}
		}
		Expect(found).To(BeTrue())
	})
})
