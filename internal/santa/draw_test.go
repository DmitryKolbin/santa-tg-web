package santa_test

import (
	"github.com/DmitryKolbin/santa-tg-web/internal/santa"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Draw", func() {
	var (
		e     *env
		owner santa.Actor
	)
	BeforeEach(func() {
		e = newEnv()
		owner = e.bare(9)
	})

	readiness := func(g santa.Game, force bool) santa.Readiness {
		report, err := e.svc.CheckReadiness(ctx, owner, g.ID, santa.DrawGame{Force: force})
		Expect(err).NotTo(HaveOccurred())
		return report
	}

	receiverOf := func(a santa.Actor, g santa.Game) string {
		r, err := e.svc.Receiver(ctx, a, g.ID)
		Expect(err).NotTo(HaveOccurred())
		return r.Name
	}

	It("is available to the organizer only", func() {
		p1 := e.user(1, "a", "a")
		g := e.game(owner, santa.CreateGame{Name: "Party"})
		e.join(g, p1)
		_, err := e.svc.CheckReadiness(ctx, p1, g.ID, santa.DrawGame{})
		Expect(kindOf(err)).To(Equal(santa.Forbidden))
		_, err = e.svc.Draw(ctx, p1, g.ID, santa.DrawGame{})
		Expect(kindOf(err)).To(Equal(santa.Forbidden))
	})

	It("needs at least two complete questionnaires", func() {
		g := e.game(owner, santa.CreateGame{Name: "Party", AllowMutualPairs: true})
		e.join(g, e.user(1, "a", "a"))
		report := readiness(g, false)
		Expect(report.Ready).To(BeFalse())
		Expect(report.Error).To(ContainSubstring("минимум два"))
		_, err := e.svc.Draw(ctx, owner, g.ID, santa.DrawGame{})
		Expect(kindOf(err)).To(Equal(santa.Unprocessable))
	})

	It("needs three players when mutual pairs are forbidden", func() {
		g := e.game(owner, santa.CreateGame{Name: "Party", AllowMutualPairs: false})
		e.join(g, e.user(1, "a", "a"), e.user(2, "a", "a"))
		report := readiness(g, false)
		Expect(report.Ready).To(BeFalse())
		Expect(report.Problems).To(ConsistOf(ContainSubstring("Разрешите взаимные пары")))
	})

	It("draws everyone, notifies members and closes the draw", func() {
		p1, p2, p3 := e.user(1, "a", "a"), e.user(2, "a", "a"), e.user(3, "a", "a")
		g := e.game(owner, santa.CreateGame{Name: "Party", SingleCycle: true})
		e.join(g, p1, p2, p3)
		report, err := e.svc.Draw(ctx, owner, g.ID, santa.DrawGame{})
		Expect(err).NotTo(HaveOccurred())
		Expect(report.Ready).To(BeTrue())
		Expect(report.Excluded).To(BeEmpty())
		Expect(e.rec.take()).To(ConsistOf(HaveField("User", p1.ID), HaveField("User", p2.ID), HaveField("User", p3.ID)))

		receivers := []string{receiverOf(p1, g), receiverOf(p2, g), receiverOf(p3, g)}
		Expect(receivers).To(ConsistOf(p1.Name, p2.Name, p3.Name))
		Expect(receiverOf(p1, g)).NotTo(Equal(p1.Name))

		_, err = e.svc.Draw(ctx, owner, g.ID, santa.DrawGame{})
		Expect(kindOf(err)).To(Equal(santa.Conflict))
		_, err = e.svc.CheckReadiness(ctx, owner, g.ID, santa.DrawGame{})
		Expect(kindOf(err)).To(Equal(santa.Conflict))
	})

	It("draws a fresh round after a reset", func() {
		p1, p2 := e.user(1, "a", "a"), e.user(2, "a", "a")
		g := e.drawn(owner, p1, p2)
		Expect(e.svc.ResetGame(ctx, owner, g.ID)).To(Succeed())
		_, err := e.svc.Draw(ctx, owner, g.ID, santa.DrawGame{})
		Expect(err).NotTo(HaveOccurred())
		Expect(receiverOf(p1, g)).To(Equal(p2.Name))

		threads, err := e.svc.Threads(ctx, p1, g.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(threads).To(HaveLen(4), "both rounds stay visible")
		Expect(threads[0].Round).To(Equal(2))
		Expect(threads[0].ReadOnly).To(BeFalse())
		Expect(threads[3].Round).To(Equal(1))
		Expect(threads[3].ReadOnly).To(BeTrue())
	})

	Describe("incomplete questionnaires", func() {
		var (
			p1, p2, p3, lazy santa.Actor
			g                santa.Game
		)
		BeforeEach(func() {
			p1, p2, p3, lazy = e.user(1, "a", "a"), e.user(2, "a", "a"), e.user(3, "a", "a"), e.bare(4)
			g = e.game(owner, santa.CreateGame{Name: "Party", AllowMutualPairs: true})
			e.join(g, p1, p2, p3, lazy)
		})

		It("blocks the draw until the organizer confirms the exclusions", func() {
			report := readiness(g, false)
			Expect(report.Ready).To(BeFalse())
			Expect(report.Excluded).To(Equal([]string{lazy.Name}))
			Expect(report.Members).To(HaveLen(4))
			Expect(report.Exclusions).NotTo(BeEmpty())

			_, err := e.svc.Draw(ctx, owner, g.ID, santa.DrawGame{})
			Expect(kindOf(err)).To(Equal(santa.Unprocessable))
			_, err = e.svc.Draw(ctx, owner, g.ID, santa.DrawGame{Force: true, Exclusions: "stale"})
			Expect(kindOf(err)).To(Equal(santa.Conflict))

			forced := readiness(g, true)
			Expect(forced.Ready).To(BeTrue())
			Expect(forced.Exclusions).To(Equal(report.Exclusions), "the fingerprint is stable")
			_, err = e.svc.Draw(ctx, owner, g.ID, santa.DrawGame{Force: true, Exclusions: forced.Exclusions})
			Expect(err).NotTo(HaveOccurred())

			_, err = e.svc.Receiver(ctx, lazy, g.ID)
			Expect(err).To(HaveOccurred(), "excluded member got a receiver")
			Expect([]string{receiverOf(p1, g), receiverOf(p2, g), receiverOf(p3, g)}).NotTo(ContainElement(lazy.Name))
		})

		It("changes the fingerprint when the set of excluded members changes", func() {
			before := readiness(g, true).Exclusions
			_, err := e.svc.SaveProfile(ctx, p3, santa.SaveProfile{})
			Expect(err).NotTo(HaveOccurred())
			after := readiness(g, true)
			Expect(after.Excluded).To(ConsistOf(p3.Name, lazy.Name))
			Expect(after.Exclusions).NotTo(Equal(before))

			_, err = e.svc.Draw(ctx, owner, g.ID, santa.DrawGame{Force: true, Exclusions: before})
			Expect(kindOf(err)).To(Equal(santa.Conflict))
		})
	})

	Describe("explanations", func() {
		It("names players nobody can ship to and players who cannot ship", func() {
			p1, p2 := e.user(1, "a", "a"), e.user(2, "a", "a")
			island := e.user(3, "c", "b")
			g := e.game(owner, santa.CreateGame{Name: "Party", AllowMutualPairs: true})
			e.join(g, p1, p2, island)
			report := readiness(g, false)
			Expect(report.Ready).To(BeFalse())
			Expect(report.Error).To(ContainSubstring("направлениями доставки"))
			Expect(report.Problems).To(ContainElement(SatisfyAll(ContainSubstring(island.Name), ContainSubstring("(Beta)"))))
			Expect(report.Problems).To(ContainElement(SatisfyAll(ContainSubstring("«Gamma»"), ContainSubstring(island.Name))))
		})

		It("blames blocked pairs when shipping alone would work", func() {
			p1, p2, p3 := e.user(1, "a", "a"), e.user(2, "a", "a"), e.user(3, "a", "a")
			g := e.game(owner, santa.CreateGame{Name: "Party", AllowMutualPairs: true})
			e.join(g, p1, p2, p3)
			Expect(e.svc.Block(ctx, owner, g.ID, santa.BlockedPair{Sender: p1.ID, Receiver: p2.ID})).To(Succeed())
			Expect(e.svc.Block(ctx, owner, g.ID, santa.BlockedPair{Sender: p1.ID, Receiver: p3.ID})).To(Succeed())
			report := readiness(g, false)
			Expect(report.Ready).To(BeFalse())
			Expect(report.Error).To(ContainSubstring("запретами"))
			Expect(report.Problems).To(ConsistOf(ContainSubstring(p1.Name + " не может никому дарить")))

			Expect(e.svc.Unblock(ctx, owner, g.ID, santa.BlockedPair{Sender: p1.ID, Receiver: p3.ID})).To(Succeed())
			Expect(readiness(g, false).Ready).To(BeTrue())
		})

		It("names a receiver every possible santa is blocked from", func() {
			p1, p2, p3 := e.user(1, "a", "a"), e.user(2, "a", "a"), e.user(3, "a", "a")
			g := e.game(owner, santa.CreateGame{Name: "Party", AllowMutualPairs: true})
			e.join(g, p1, p2, p3)
			Expect(e.svc.Block(ctx, owner, g.ID, santa.BlockedPair{Sender: p1.ID, Receiver: p3.ID})).To(Succeed())
			Expect(e.svc.Block(ctx, owner, g.ID, santa.BlockedPair{Sender: p2.ID, Receiver: p3.ID})).To(Succeed())
			report := readiness(g, false)
			Expect(report.Problems).To(ConsistOf(ContainSubstring(p3.Name + " остаётся без Санты")))
		})

		It("suggests relaxing the single-chain rule for separate groups", func() {
			g := e.game(owner, santa.CreateGame{Name: "Party", SingleCycle: true, AllowMutualPairs: true})
			e.join(g, e.user(1, "a", "a"), e.user(2, "a", "a"), e.user(3, "b", "b"), e.user(4, "b", "b"))
			report := readiness(g, false)
			Expect(report.Ready).To(BeFalse())
			Expect(report.Problems).To(ConsistOf(ContainSubstring("Только одна цепочка")))
		})

		It("suggests allowing mutual pairs when shipping forces them", func() {
			g := e.game(owner, santa.CreateGame{Name: "Party", AllowMutualPairs: false})
			e.join(g, e.user(1, "a", "a"), e.user(2, "a", "a"), e.user(3, "b", "b"), e.user(4, "b", "b"))
			report := readiness(g, false)
			Expect(report.Ready).To(BeFalse())
			Expect(report.Problems).To(ConsistOf(ContainSubstring("Разрешить взаимные пары")))
		})

		It("explains that both rules cannot hold together", func() {
			g := e.game(owner, santa.CreateGame{Name: "Party", SingleCycle: true, AllowMutualPairs: false})
			e.join(g, e.user(1, "a", "a"), e.user(2, "a", "a"), e.user(3, "b", "b"), e.user(4, "b", "b"))
			report := readiness(g, false)
			Expect(report.Ready).To(BeFalse())
			Expect(report.Problems).To(ConsistOf(ContainSubstring("Ослабьте одно из правил")))
		})
	})
})
