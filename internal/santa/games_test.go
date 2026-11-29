package santa_test

import (
	"database/sql"
	"strings"

	"github.com/DmitryKolbin/santa-tg-web/internal/santa"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func ptr[T any](v T) *T { return &v }

var _ = Describe("Games", func() {
	var e *env
	BeforeEach(func() { e = newEnv() })

	Describe("creation and visibility", func() {
		It("validates and trims the name", func() {
			owner := e.bare(1)
			for _, name := range []string{"", "   ", strings.Repeat("я", santa.MaxGameName+1)} {
				_, err := e.svc.CreateGame(ctx, owner, santa.CreateGame{Name: name})
				Expect(kindOf(err)).To(Equal(santa.Invalid), "name %q", name)
			}
			g := e.game(owner, santa.CreateGame{Name: "  " + strings.Repeat("я", santa.MaxGameName) + " "})
			Expect(g.Name).To(Equal(strings.Repeat("я", santa.MaxGameName)))
			Expect(g.Round).To(Equal(1))
			Expect(g.IsOwner).To(BeTrue())
			Expect(g.IsMember).To(BeFalse(), "creator is not a member until they join")
		})

		It("shows the invite link only to the organizer", func() {
			owner, member := e.bare(1), e.bare(2)
			g := e.game(owner, santa.CreateGame{Name: "Party"})
			Expect(g.InviteURL).To(HavePrefix("https://t.me/santa_bot?startapp="))
			e.join(g, member)

			seen, err := e.svc.Game(ctx, member, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(seen.IsOwner).To(BeFalse())
			Expect(seen.InviteURL).To(BeEmpty())
			Expect(seen.Count).To(Equal(1))
		})

		It("hides games from outsiders and reports unknown games", func() {
			owner, outsider := e.bare(1), e.bare(2)
			g := e.game(owner, santa.CreateGame{Name: "Party"})
			_, err := e.svc.Game(ctx, outsider, g.ID)
			Expect(kindOf(err)).To(Equal(santa.Forbidden))
			_, err = e.svc.Game(ctx, owner, g.ID+100)
			Expect(err).To(MatchError(sql.ErrNoRows))

			games, err := e.svc.Games(ctx, outsider)
			Expect(err).NotTo(HaveOccurred())
			Expect(games).To(BeEmpty())
		})

		It("lists own and joined games newest first", func() {
			a, b := e.bare(1), e.bare(2)
			first := e.game(a, santa.CreateGame{Name: "First"})
			second := e.game(b, santa.CreateGame{Name: "Second"})
			e.game(b, santa.CreateGame{Name: "Not joined"})
			e.join(second, a)

			games, err := e.svc.Games(ctx, a)
			Expect(err).NotTo(HaveOccurred())
			Expect(games).To(HaveLen(2))
			Expect(games[0].ID).To(Equal(second.ID))
			Expect(games[1].ID).To(Equal(first.ID))
		})

		It("lists missing questionnaire fields only for members before the draw", func() {
			owner, member := e.bare(1), e.bare(2)
			g := e.game(owner, santa.CreateGame{Name: "Party"})
			e.join(g, member)

			seen, err := e.svc.Game(ctx, member, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(seen.Missing).To(ConsistOf("Адрес", "Местоположение", "Направления отправки"))

			own, err := e.svc.Game(ctx, owner, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(own.Missing).To(BeEmpty(), "organizer who did not join must not be nagged")

			_, err = e.svc.SaveProfile(ctx, member, santa.SaveProfile{Address: "   ", Location: "a", Destinations: []string{"a"}})
			Expect(err).NotTo(HaveOccurred())
			seen, err = e.svc.Game(ctx, member, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(seen.Missing).To(Equal([]string{"Адрес"}))
		})
	})

	Describe("settings", func() {
		It("updates only the given fields", func() {
			owner := e.bare(1)
			g := e.game(owner, santa.CreateGame{Name: "Party", SingleCycle: true, AllowMutualPairs: true})
			updated, err := e.svc.UpdateGame(ctx, owner, g.ID, santa.UpdateGame{AllowMutualPairs: ptr(false)})
			Expect(err).NotTo(HaveOccurred())
			Expect(updated.Name).To(Equal("Party"))
			Expect(updated.SingleCycle).To(BeTrue())
			Expect(updated.AllowMutualPairs).To(BeFalse())

			updated, err = e.svc.UpdateGame(ctx, owner, g.ID, santa.UpdateGame{Name: ptr(" Renamed ")})
			Expect(err).NotTo(HaveOccurred())
			Expect(updated.Name).To(Equal("Renamed"))
			Expect(updated.AllowMutualPairs).To(BeFalse())
		})

		It("refuses blank names, non-organizers and started games", func() {
			owner, member := e.user(1, "a", "a"), e.user(2, "a", "a")
			g := e.game(owner, santa.CreateGame{Name: "Party", AllowMutualPairs: true})
			e.join(g, owner, member)

			_, err := e.svc.UpdateGame(ctx, owner, g.ID, santa.UpdateGame{Name: ptr(" ")})
			Expect(kindOf(err)).To(Equal(santa.Invalid))
			_, err = e.svc.UpdateGame(ctx, member, g.ID, santa.UpdateGame{SingleCycle: ptr(true)})
			Expect(kindOf(err)).To(Equal(santa.Forbidden))

			_, err = e.svc.Draw(ctx, owner, g.ID, santa.DrawGame{})
			Expect(err).NotTo(HaveOccurred())
			_, err = e.svc.UpdateGame(ctx, owner, g.ID, santa.UpdateGame{SingleCycle: ptr(true)})
			Expect(kindOf(err)).To(Equal(santa.Conflict))

			current, err := e.svc.Game(ctx, owner, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(current.Name).To(Equal("Party"))
			Expect(current.SingleCycle).To(BeFalse())
		})
	})

	Describe("reset", func() {
		It("requires a draw, moves to the next round and notifies members", func() {
			owner := e.bare(9)
			p1, p2 := e.user(1, "a", "a"), e.user(2, "a", "a")
			g := e.game(owner, santa.CreateGame{Name: "Winter", AllowMutualPairs: true})
			e.join(g, p1, p2)
			Expect(kindOf(e.svc.ResetGame(ctx, owner, g.ID))).To(Equal(santa.Conflict))

			_, err := e.svc.Draw(ctx, owner, g.ID, santa.DrawGame{})
			Expect(err).NotTo(HaveOccurred())
			receiver, err := e.svc.Receiver(ctx, p1, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(receiver.Name).To(Equal(p2.Name))
			e.rec.take()

			Expect(kindOf(e.svc.ResetGame(ctx, p1, g.ID))).To(Equal(santa.Forbidden))
			Expect(e.svc.ResetGame(ctx, owner, g.ID)).To(Succeed())
			Expect(e.rec.take()).To(ConsistOf(
				HaveField("User", p1.ID), HaveField("User", p2.ID),
			))

			current, err := e.svc.Game(ctx, owner, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(current.Started).To(BeFalse())
			Expect(current.Round).To(Equal(2))
			_, err = e.svc.Receiver(ctx, p1, g.ID)
			Expect(kindOf(err)).To(Equal(santa.Conflict))
		})
	})

	Describe("archive", func() {
		It("freezes the setup until the organizer reopens the game", func() {
			owner, member := e.user(1, "a", "a"), e.user(2, "a", "a")
			g := e.game(owner, santa.CreateGame{Name: "Party", AllowMutualPairs: true})
			e.join(g, owner, member)

			Expect(kindOf(e.svc.FinishGame(ctx, member, g.ID))).To(Equal(santa.Forbidden))
			Expect(kindOf(e.svc.ReopenGame(ctx, owner, g.ID))).To(Equal(santa.Conflict))
			Expect(e.svc.FinishGame(ctx, owner, g.ID)).To(Succeed())
			Expect(e.rec.take()).To(ConsistOf(HaveField("User", owner.ID), HaveField("User", member.ID)))

			Expect(kindOf(e.svc.FinishGame(ctx, owner, g.ID))).To(Equal(santa.Conflict))
			_, err := e.svc.UpdateGame(ctx, owner, g.ID, santa.UpdateGame{Name: ptr("New")})
			Expect(kindOf(err)).To(Equal(santa.Conflict))
			_, err = e.svc.Draw(ctx, owner, g.ID, santa.DrawGame{})
			Expect(kindOf(err)).To(Equal(santa.Conflict))
			Expect(kindOf(e.svc.Block(ctx, owner, g.ID, santa.BlockedPair{Sender: owner.ID, Receiver: member.ID}))).To(Equal(santa.Conflict))
			Expect(kindOf(e.svc.RemoveMember(ctx, owner, g.ID, member.ID))).To(Equal(santa.Conflict))

			Expect(kindOf(e.svc.ReopenGame(ctx, member, g.ID))).To(Equal(santa.Forbidden))
			Expect(e.svc.ReopenGame(ctx, owner, g.ID)).To(Succeed())
			Expect(e.rec.take()).To(BeEmpty(), "reopening is silent")
			_, err = e.svc.UpdateGame(ctx, owner, g.ID, santa.UpdateGame{Name: ptr("New")})
			Expect(err).NotTo(HaveOccurred())
		})
	})

	Describe("invites", func() {
		It("describes the game behind an invite", func() {
			owner, guest := e.bare(1), e.bare(2)
			g := e.game(owner, santa.CreateGame{Name: "Party"})
			info, err := e.svc.Invite(ctx, guest, invite(g))
			Expect(err).NotTo(HaveOccurred())
			Expect(info).To(Equal(santa.Invite{ID: g.ID, Name: "Party", CreatorName: owner.Name}))

			_, err = e.svc.Invite(ctx, guest, "unknown")
			Expect(err).To(MatchError(sql.ErrNoRows))
			_, err = e.svc.Join(ctx, guest, "unknown")
			Expect(err).To(MatchError(sql.ErrNoRows))
		})

		It("is idempotent for members, even after the draw or archive", func() {
			owner := e.bare(9)
			p1, p2 := e.user(1, "a", "a"), e.user(2, "a", "a")
			g := e.drawn(owner, p1, p2)
			Expect(e.svc.FinishGame(ctx, owner, g.ID)).To(Succeed())
			joined, err := e.svc.Join(ctx, p1, invite(g))
			Expect(err).NotTo(HaveOccurred())
			Expect(joined.ID).To(Equal(g.ID))
		})

		It("closes after the draw and after the archive", func() {
			owner, latecomer := e.bare(9), e.bare(3)
			g := e.drawn(owner, e.user(1, "a", "a"), e.user(2, "a", "a"))
			_, err := e.svc.Join(ctx, latecomer, invite(g))
			Expect(kindOf(err)).To(Equal(santa.Conflict))

			archived := e.game(owner, santa.CreateGame{Name: "Old"})
			Expect(e.svc.FinishGame(ctx, owner, archived.ID)).To(Succeed())
			_, err = e.svc.Join(ctx, latecomer, invite(archived))
			Expect(kindOf(err)).To(Equal(santa.Conflict))
		})

		It("stops at the member limit", func() {
			owner := e.bare(1000)
			g := e.game(owner, santa.CreateGame{Name: "Crowd"})
			for id := int64(1); id <= santa.MaxMembers; id++ {
				e.join(g, e.bare(id))
			}
			_, err := e.svc.Join(ctx, e.bare(santa.MaxMembers+1), invite(g))
			Expect(kindOf(err)).To(Equal(santa.Invalid))
			current, err := e.svc.Game(ctx, owner, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(current.Count).To(Equal(santa.MaxMembers))
		})
	})
})
