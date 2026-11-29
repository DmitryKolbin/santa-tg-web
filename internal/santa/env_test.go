package santa_test

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"sync"

	"github.com/DmitryKolbin/santa-tg-web/internal/santa"
	"github.com/DmitryKolbin/santa-tg-web/internal/store"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	_ "github.com/uptrace/bun/driver/sqliteshim"
)

var ctx = context.Background()

type note struct {
	User int64
	Text string
}

type recorder struct {
	mu    sync.Mutex
	notes []note
	// buttons keeps the buttons of the latest notification per user.
	buttons map[int64][]santa.Button
}

func (r *recorder) Notify(user int64, text string, buttons ...santa.Button) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.notes = append(r.notes, note{user, text})
	if r.buttons == nil {
		r.buttons = map[int64][]santa.Button{}
	}
	r.buttons[user] = buttons
}

// buttonsOf returns the buttons of the latest notification sent to user.
func (r *recorder) buttonsOf(user int64) []santa.Button {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buttons[user]
}

// take returns the notifications collected so far and forgets them.
func (r *recorder) take() []note {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := r.notes
	r.notes = nil
	return result
}

type env struct {
	svc     *santa.Service
	st      *store.Store
	uploads string
	rec     *recorder
}

func newEnv() *env {
	sqldb, err := store.Open(filepath.Join(GinkgoT().TempDir(), "santa.db"))
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(sqldb.Close)
	db := store.New(sqldb)
	Expect(store.Migrate(ctx, db)).To(Succeed())
	st := store.NewStore(db)
	e := &env{st: st, uploads: GinkgoT().TempDir(), rec: &recorder{}}
	e.svc = santa.New(st, santa.Options{
		Uploads:   e.uploads,
		BotName:   "santa_bot",
		Locations: map[string]string{"a": "Alpha", "b": "Beta", "c": "Gamma"},
		Notifier:  e.rec,
	})
	return e
}

func actor(id int64) santa.Actor {
	return santa.Actor{ID: id, Name: "User " + string(rune('A'+id-1))}
}

// user registers a player with a complete questionnaire living in location
// and shipping to destinations.
func (e *env) user(id int64, location string, destinations ...string) santa.Actor {
	a := actor(id)
	Expect(e.svc.EnsureUser(ctx, a)).To(Succeed())
	_, err := e.svc.SaveProfile(ctx, a, santa.SaveProfile{Address: "Street " + a.Name, Wishlist: "Socks", Location: location, Destinations: destinations})
	Expect(err).NotTo(HaveOccurred())
	return a
}

// bare registers a player who has not filled the questionnaire.
func (e *env) bare(id int64) santa.Actor {
	a := actor(id)
	Expect(e.svc.EnsureUser(ctx, a)).To(Succeed())
	return a
}

func (e *env) game(owner santa.Actor, input santa.CreateGame) santa.Game {
	g, err := e.svc.CreateGame(ctx, owner, input)
	Expect(err).NotTo(HaveOccurred())
	return g
}

func invite(g santa.Game) string {
	Expect(g.InviteURL).To(ContainSubstring("startapp="))
	token, err := url.QueryUnescape(strings.SplitN(g.InviteURL, "startapp=", 2)[1])
	Expect(err).NotTo(HaveOccurred())
	return token
}

func (e *env) join(g santa.Game, players ...santa.Actor) {
	for _, p := range players {
		_, err := e.svc.Join(ctx, p, invite(g))
		Expect(err).NotTo(HaveOccurred())
	}
}

// drawn creates a started game whose members all live in and ship to "a".
func (e *env) drawn(owner santa.Actor, players ...santa.Actor) santa.Game {
	g := e.game(owner, santa.CreateGame{Name: "Winter", AllowMutualPairs: true})
	e.join(g, players...)
	report, err := e.svc.Draw(ctx, owner, g.ID, santa.DrawGame{})
	Expect(err).NotTo(HaveOccurred())
	Expect(report.Ready).To(BeTrue(), "%#v", report)
	e.rec.take()
	return g
}

// threadOf returns the key of the thread where side is "receiver" (the actor is the santa)
// or "santa" (the actor is the receiver).
func (e *env) threadOf(a santa.Actor, game int64, side string) santa.Thread {
	threads, err := e.svc.Threads(ctx, a, game)
	Expect(err).NotTo(HaveOccurred())
	for _, t := range threads {
		if t.Side == side {
			return t
		}
	}
	Fail("no " + side + " thread")
	return santa.Thread{}
}

func kindOf(err error) santa.ErrorKind {
	var serviceError santa.Error
	if errors.As(err, &serviceError) {
		return serviceError.Kind
	}
	return 0
}

func upload(name string, content []byte) *santa.Upload {
	return &santa.Upload{Reader: bytes.NewReader(content), Name: name, Size: int64(len(content))}
}
