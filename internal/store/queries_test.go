package store_test

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/DmitryKolbin/santa-tg-web/internal/store"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Queries", func() {
	var (
		st    *store.Store
		games []*store.Game
		ctx   = context.Background()
	)

	BeforeEach(func() {
		games = nil
		sqldb, err := store.Open(GinkgoT().TempDir() + "/q.db")
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(sqldb.Close)
		db := store.New(sqldb)
		Expect(store.Migrate(ctx, db)).To(Succeed())
		st = store.NewStore(db)
		for id := int64(1); id <= 3; id++ {
			Expect(st.EnsureUser(ctx, id, fmt.Sprintf("User %d", id))).To(Succeed())
		}
	})

	newGame := func(creator int64, members ...int64) *store.Game {
		g := &store.Game{Name: "Game", CreatorID: creator, Invite: fmt.Sprintf("invite-%d", len(games)), Round: 1}
		games = append(games, g)
		Expect(st.CreateGame(ctx, g)).To(Succeed())
		for _, m := range members {
			Expect(st.AddMember(ctx, g.ID, m)).To(Succeed())
		}
		return g
	}

	thread := func(key string) *string { return &key }

	Describe("users", func() {
		It("renames on repeated contact without touching the questionnaire", func() {
			Expect(st.UpdateProfile(ctx, &store.User{ID: 1, Address: "Addr", Wishlist: "Wish", Location: "a", Destinations: store.StringList{"a"}})).To(Succeed())
			Expect(st.EnsureUser(ctx, 1, "Renamed")).To(Succeed())
			u, err := st.User(ctx, 1)
			Expect(err).NotTo(HaveOccurred())
			Expect(u.Name).To(Equal("Renamed"))
			Expect(u.Address).To(Equal("Addr"))
			Expect(u.Destinations).To(Equal(store.StringList{"a"}))
		})

		It("starts new users with an empty destinations list", func() {
			u, err := st.User(ctx, 2)
			Expect(err).NotTo(HaveOccurred())
			Expect(u.Destinations).To(BeEmpty())
			_, err = st.User(ctx, 404)
			Expect(err).To(MatchError(sql.ErrNoRows))
		})

		It("lists santas only of the current round of started games", func() {
			g := newGame(3, 1, 2)
			Expect(st.CreateAssignment(ctx, &store.Assignment{Thread: "t1", GameID: g.ID, Round: 1, SenderID: 1, ReceiverID: 2})).To(Succeed())
			senders, err := st.ActiveSenders(ctx, 2)
			Expect(err).NotTo(HaveOccurred())
			Expect(senders).To(BeEmpty(), "game not started")

			Expect(st.UpdateGame(ctx, &store.Game{ID: g.ID, Started: true}, "started")).To(Succeed())
			senders, err = st.ActiveSenders(ctx, 2)
			Expect(err).NotTo(HaveOccurred())
			Expect(senders).To(Equal([]store.ActiveSender{{ID: 1, GameName: "Game"}}))

			Expect(st.UpdateGame(ctx, &store.Game{ID: g.ID, Finished: true}, "finished")).To(Succeed())
			senders, err = st.ActiveSenders(ctx, 2)
			Expect(err).NotTo(HaveOccurred())
			Expect(senders).To(BeEmpty(), "archived game")
			Expect(st.UpdateGame(ctx, &store.Game{ID: g.ID, Finished: false}, "finished")).To(Succeed())

			Expect(st.UpdateGame(ctx, &store.Game{ID: g.ID, Started: true, Round: 2}, "started", "round")).To(Succeed())
			senders, err = st.ActiveSenders(ctx, 2)
			Expect(err).NotTo(HaveOccurred())
			Expect(senders).To(BeEmpty(), "previous round leaked")
		})
	})

	Describe("games", func() {
		It("finds games by invite and computes per-user flags", func() {
			g := newGame(1, 2)
			view, err := st.GameViewByInvite(ctx, 3, g.Invite)
			Expect(err).NotTo(HaveOccurred())
			Expect(view.ID).To(Equal(g.ID))
			Expect(view.IsMember).To(BeFalse())
			Expect(view.MemberCount).To(Equal(1))
			Expect(view.CreatorName).To(Equal("User 1"))
			_, err = st.GameViewByInvite(ctx, 3, "nope")
			Expect(err).To(MatchError(sql.ErrNoRows))
		})

		It("updates only the listed columns", func() {
			g := newGame(1)
			Expect(st.UpdateGame(ctx, &store.Game{ID: g.ID, Name: "ignored", Finished: true}, "finished")).To(Succeed())
			view, err := st.GameView(ctx, 1, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(view.Name).To(Equal("Game"))
			Expect(view.Finished).To(BeTrue())
			Expect(view.Round).To(Equal(1))
		})

		It("adds members idempotently and orders them", func() {
			g := newGame(1, 3, 2, 3)
			ids, err := st.MemberIDs(ctx, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(ids).To(Equal([]int64{2, 3}))
		})

		It("removes a member together with their blocked pairs only in that game", func() {
			g, other := newGame(1, 1, 2, 3), newGame(1, 1, 2, 3)
			for _, game := range []int64{g.ID, other.ID} {
				Expect(st.AddBlockedPair(ctx, &store.BlockedPair{GameID: game, SenderID: 1, ReceiverID: 2})).To(Succeed())
				Expect(st.AddBlockedPair(ctx, &store.BlockedPair{GameID: game, SenderID: 3, ReceiverID: 1})).To(Succeed())
				Expect(st.AddBlockedPair(ctx, &store.BlockedPair{GameID: game, SenderID: 2, ReceiverID: 3})).To(Succeed())
			}
			Expect(st.RemoveMember(ctx, g.ID, 1)).To(Succeed())

			pairs, err := st.BlockedPairs(ctx, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(pairs).To(Equal([]store.BlockedPair{{GameID: g.ID, SenderID: 2, ReceiverID: 3}}))
			pairs, err = st.BlockedPairs(ctx, other.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(pairs).To(HaveLen(3))
			ok, err := st.IsMember(ctx, g.ID, 1)
			Expect(err).NotTo(HaveOccurred())
			Expect(ok).To(BeFalse())
		})

		It("refuses self-blocks and members of unknown games", func() {
			g := newGame(1, 1)
			Expect(st.AddBlockedPair(ctx, &store.BlockedPair{GameID: g.ID, SenderID: 1, ReceiverID: 1})).NotTo(Succeed())
			Expect(st.AddMember(ctx, 999, 1)).NotTo(Succeed())
		})

		It("keeps one assignment per sender and round", func() {
			g := newGame(1, 1, 2)
			Expect(st.CreateAssignment(ctx, &store.Assignment{Thread: "t1", GameID: g.ID, Round: 1, SenderID: 1, ReceiverID: 2})).To(Succeed())
			Expect(st.CreateAssignment(ctx, &store.Assignment{Thread: "t2", GameID: g.ID, Round: 1, SenderID: 1, ReceiverID: 2})).NotTo(Succeed())
			Expect(st.CreateAssignment(ctx, &store.Assignment{Thread: "t1", GameID: g.ID, Round: 2, SenderID: 1, ReceiverID: 2})).NotTo(Succeed(), "thread keys must be unique")
			Expect(st.CreateAssignment(ctx, &store.Assignment{Thread: "t3", GameID: g.ID, Round: 2, SenderID: 1, ReceiverID: 2})).To(Succeed())

			receiver, err := st.ReceiverOf(ctx, g.ID, 2, 1)
			Expect(err).NotTo(HaveOccurred())
			Expect(receiver).To(Equal(int64(2)))
			_, err = st.ReceiverOf(ctx, g.ID, 3, 1)
			Expect(err).To(MatchError(sql.ErrNoRows))
		})
	})

	Describe("messages", func() {
		var g *store.Game
		BeforeEach(func() {
			g = newGame(3, 1, 2)
			Expect(st.CreateAssignment(ctx, &store.Assignment{Thread: "t1", GameID: g.ID, Round: 1, SenderID: 1, ReceiverID: 2})).To(Succeed())
		})

		message := func(sender int64, key string, text string) {
			m := &store.Message{GameID: g.ID, Round: 1, SenderID: sender, Text: text}
			if key != "" {
				m.Thread = thread(key)
				receiver := int64(3) - sender
				m.ReceiverID = &receiver
			}
			Expect(st.CreateMessage(ctx, m)).To(Succeed())
		}

		It("pages by cursor in batches of one hundred", func() {
			for i := range 105 {
				message(1, "t1", fmt.Sprint(i))
			}
			first, err := st.Messages(ctx, 2, g.ID, "t1", 0)
			Expect(err).NotTo(HaveOccurred())
			Expect(first).To(HaveLen(100))
			Expect(first[0].Text).To(Equal("0"))
			Expect(first[0].Mine).To(BeFalse())
			Expect(first[0].Created).NotTo(BeEmpty())
			rest, err := st.Messages(ctx, 2, g.ID, "t1", first[99].ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(rest).To(HaveLen(5))
			Expect(rest[4].Text).To(Equal("104"))
		})

		It("never moves the read marker backwards", func() {
			for i := range 3 {
				message(1, "t1", fmt.Sprint(i))
			}
			all, err := st.Messages(ctx, 2, g.ID, "t1", 0)
			Expect(err).NotTo(HaveOccurred())
			unread := func() int {
				threads, err := st.Threads(ctx, g.ID, 2)
				Expect(err).NotTo(HaveOccurred())
				return threads[0].UnreadCount
			}
			Expect(unread()).To(Equal(3))
			Expect(st.MarkRead(ctx, 2, g.ID, "t1", all[2].ID)).To(Succeed())
			Expect(st.MarkRead(ctx, 2, g.ID, "t1", all[0].ID)).To(Succeed())
			Expect(unread()).To(BeZero())
		})

		It("counts unread only for messages addressed to the user", func() {
			message(1, "t1", "to 2")
			message(2, "t1", "to 1")
			message(2, "t1", "to 1 again")
			santa, err := st.Threads(ctx, g.ID, 1)
			Expect(err).NotTo(HaveOccurred())
			Expect(santa).To(HaveLen(1))
			Expect(santa[0].UnreadCount).To(Equal(2))
			Expect(santa[0].ReceiverName).To(Equal("User 2"))
		})

		It("keeps announcement reads apart from thread reads", func() {
			message(3, "", "news 1")
			message(3, "", "news 2")
			message(1, "t1", "private")
			count, err := st.UnreadAnnouncements(ctx, 1, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(count).To(Equal(2))
			own, err := st.UnreadAnnouncements(ctx, 3, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(own).To(BeZero())

			news, err := st.Messages(ctx, 1, g.ID, "", 0)
			Expect(err).NotTo(HaveOccurred())
			Expect(news).To(HaveLen(2))
			Expect(st.MarkRead(ctx, 1, g.ID, "", news[1].ID)).To(Succeed())
			count, err = st.UnreadAnnouncements(ctx, 1, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(count).To(BeZero())

			threads, err := st.Threads(ctx, g.ID, 2)
			Expect(err).NotTo(HaveOccurred())
			Expect(threads[0].UnreadCount).To(Equal(1))

			latest, err := st.LatestAnnouncement(ctx, 1, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(latest.Text).To(Equal("news 2"))
		})

		It("finds files by key but never by the empty key of text messages", func() {
			message(1, "t1", "text only")
			receiver := int64(2)
			Expect(st.CreateMessage(ctx, &store.Message{Thread: thread("t1"), GameID: g.ID, Round: 1, SenderID: 1, ReceiverID: &receiver, FileKey: "k1", FileName: "a.png", FileType: "image/png"})).To(Succeed())
			f, err := st.File(ctx, "k1")
			Expect(err).NotTo(HaveOccurred())
			Expect(f).To(Equal(store.File{Key: "k1", Name: "a.png", Type: "image/png", Sender: 1, Receiver: 2}))
			_, err = st.File(ctx, "")
			Expect(err).To(MatchError(sql.ErrNoRows))
		})
	})

	Describe("deliveries", func() {
		It("upserts only the given columns", func() {
			g := newGame(3, 1, 2)
			Expect(st.CreateAssignment(ctx, &store.Assignment{Thread: "t1", GameID: g.ID, Round: 1, SenderID: 1, ReceiverID: 2})).To(Succeed())
			_, err := st.Delivery(ctx, "t1")
			Expect(err).To(MatchError(sql.ErrNoRows))

			Expect(st.SaveDelivery(ctx, &store.Delivery{Thread: "t1", TrackingNumber: "RU1"}, "tracking_number")).To(Succeed())
			Expect(st.SaveDelivery(ctx, &store.Delivery{Thread: "t1", Received: true}, "received")).To(Succeed())
			d, err := st.Delivery(ctx, "t1")
			Expect(err).NotTo(HaveOccurred())
			Expect(d.TrackingNumber).To(Equal("RU1"))
			Expect(d.Received).To(BeTrue())

			Expect(st.SaveDelivery(ctx, &store.Delivery{Thread: "t1", TrackingNumber: "RU2"}, "tracking_number")).To(Succeed())
			d, err = st.Delivery(ctx, "t1")
			Expect(err).NotTo(HaveOccurred())
			Expect(d.TrackingNumber).To(Equal("RU2"))
			Expect(d.Received).To(BeTrue(), "tracking update reset the receipt")
		})
	})

	Describe("transactions", func() {
		It("reuses the outer transaction and commits on success", func() {
			Expect(st.Tx(ctx, func(tx *store.Store) error {
				return tx.Tx(ctx, func(inner *store.Store) error {
					return inner.EnsureUser(ctx, 7, "Nested")
				})
			})).To(Succeed())
			u, err := st.User(ctx, 7)
			Expect(err).NotTo(HaveOccurred())
			Expect(u.Name).To(Equal("Nested"))
		})

		It("rolls back nested work when the outer function fails", func() {
			err := st.Tx(ctx, func(tx *store.Store) error {
				Expect(tx.Tx(ctx, func(inner *store.Store) error { return inner.EnsureUser(ctx, 8, "Gone") })).To(Succeed())
				return sql.ErrTxDone
			})
			Expect(err).To(MatchError(sql.ErrTxDone))
			_, err = st.User(ctx, 8)
			Expect(err).To(MatchError(sql.ErrNoRows))
		})
	})
})
