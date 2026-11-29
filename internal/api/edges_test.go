package api_test

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("API edges", func() {
	var (
		db *sql.DB
		h  http.Handler
	)
	BeforeEach(func() {
		var err error
		db, err = sql.Open("sqliteshim", filepath.Join(GinkgoT().TempDir(), "edges.db"))
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(db.Close)
		s, err := New(db, testToken, "https://app.example", "bot", GinkgoT().TempDir(), map[string]string{"a": "Alpha"}, nil)
		Expect(err).NotTo(HaveOccurred())
		h = s.Handler()
	})

	raw := func(id int64, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://test/api"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "tma "+signed(id, time.Now().Unix()))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		return res
	}

	It("reports health and fails it when the database is gone", func() {
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest("GET", "http://test/healthz", nil))
		Expect(res.Code).To(Equal(200))
		Expect(res.Body.String()).To(Equal("ok"))

		Expect(db.Close()).To(Succeed())
		res = httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest("GET", "http://test/healthz", nil))
		Expect(res.Code).To(Equal(http.StatusServiceUnavailable))
	})

	It("serves the profile and the location list", func() {
		profile := decodeResponse[map[string]any](GinkgoT(), requestJSON(h, 1, "GET", "/me", nil), 200)
		Expect(profile).To(HaveKeyWithValue("name", "User 1"))
		Expect(profile).To(HaveKeyWithValue("destinations", BeEmpty()))
		locations := decodeResponse[map[string]string](GinkgoT(), requestJSON(h, 1, "GET", "/locations", nil), 200)
		Expect(locations).To(Equal(map[string]string{"a": "Alpha"}))
	})

	It("sets security headers and disables caching of private data", func() {
		res := requestJSON(h, 1, "GET", "/me", nil)
		Expect(res.Header().Get("X-Content-Type-Options")).To(Equal("nosniff"))
		Expect(res.Header().Get("Referrer-Policy")).To(Equal("no-referrer"))
		Expect(res.Header().Get("Cache-Control")).To(Equal("no-store"))
	})

	It("rejects missing, forged and stale init data", func() {
		for _, auth := range []string{"", "tma garbage", "tma " + signed(1, time.Now().Add(-48*time.Hour).Unix()), "tma " + strings.Replace(signed(1, time.Now().Unix()), "User", "Evil", 1)} {
			req := httptest.NewRequest("GET", "http://test/api/me", nil)
			req.Header.Set("Authorization", auth)
			res := httptest.NewRecorder()
			h.ServeHTTP(res, req)
			Expect(res.Code).To(Equal(http.StatusUnauthorized), "auth %q", auth)
		}
	})

	DescribeTable("rejects malformed requests with 400",
		func(method, path, body string) {
			decodeResponse[game](GinkgoT(), requestJSON(h, 1, "POST", "/games", map[string]any{"name": "G"}), 200)
			res := raw(1, method, path, body)
			Expect(res.Code).To(Equal(http.StatusBadRequest), res.Body.String())
			Expect(res.Body.String()).To(ContainSubstring(`"error"`))
		},
		Entry("non-numeric game id", "GET", "/games/abc", ""),
		Entry("zero game id", "GET", "/games/0", ""),
		Entry("negative game id", "GET", "/games/-1", ""),
		Entry("bad member id", "DELETE", "/games/1/members/x", ""),
		Entry("bad blocked pair id", "DELETE", "/games/1/blocked/1/0", ""),
		Entry("bad cursor", "GET", "/games/1/announcements?after=x", ""),
		Entry("negative cursor", "GET", "/games/1/announcements?after=-5", ""),
		Entry("invalid JSON", "PUT", "/me", "{"),
		Entry("unknown field", "PUT", "/me", `{"address":"x","admin":true}`),
		Entry("trailing data", "PUT", "/me", `{"address":"x"}{"address":"y"}`),
		Entry("wrong type", "PATCH", "/games/1", `{"single_cycle":"yes"}`),
	)

	It("maps missing records to 404 and unknown routes to 404", func() {
		decodeResponse[map[string]string](GinkgoT(), requestJSON(h, 1, "GET", "/games/999", nil), 404)
		decodeResponse[map[string]string](GinkgoT(), requestJSON(h, 1, "GET", "/invites/nope", nil), 404)
		decodeResponse[map[string]string](GinkgoT(), requestJSON(h, 1, "GET", "/threads/nope/messages", nil), 404)
		decodeResponse[map[string]string](GinkgoT(), requestJSON(h, 1, "GET", "/files/nope", nil), 404)
		Expect(requestJSON(h, 1, "GET", "/nothing", nil).Code).To(Equal(404))
	})

	It("accepts an explicit zero cursor", func() {
		g := decodeResponse[game](GinkgoT(), requestJSON(h, 1, "POST", "/games", map[string]any{"name": "G"}), 200)
		Expect(g.SingleCycle).To(BeTrue(), "new games default to one chain")
		Expect(g.AllowMutualPairs).To(BeTrue(), "new games default to allowing mutual pairs")
		list := decodeResponse[[]message](GinkgoT(), raw(1, "GET", "/games/1/announcements?after=0", ""), 200)
		Expect(list).To(BeEmpty())
	})
})
