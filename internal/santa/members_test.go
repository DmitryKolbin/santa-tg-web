package santa_test

import (
	"github.com/DmitryKolbin/santa-tg-web/internal/santa"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Members", func() {
	var (
		e                 *env
		owner, p1, p2, p3 santa.Actor
		g                 santa.Game
	)
	BeforeEach(func() {
		e = newEnv()
		owner = e.user(9, "a", "a")
		p1, p2, p3 = e.user(1, "a", "a"), e.user(2, "a", "a"), e.bare(3)
		g = e.game(owner, santa.CreateGame{Name: "Party", AllowMutualPairs: true})
		e.join(g, owner, p1, p2, p3)
	})

	members := func() []santa.GameMember {
		result, err := e.svc.Members(ctx, owner, g.ID)
		Expect(err).NotTo(HaveOccurred())
		return result
	}

	It("lists members with their questionnaire state for the organizer only", func() {
		_, err := e.svc.Members(ctx, p1, g.ID)
		Expect(kindOf(err)).To(Equal(santa.Forbidden))

		list := members()
		Expect(list).To(HaveLen(4))
		Expect(list[0].ID).To(Equal(p1.ID), "members are ordered by id")
		Expect(list[0].Missing).To(BeEmpty())
		Expect(list[0].Blocked).NotTo(BeNil(), "blocked must serialize as [] rather than null")
		Expect(list[2].ID).To(Equal(p3.ID))
		Expect(list[2].Missing).To(HaveLen(3))
		Expect(list[2].WishlistEmpty).To(BeTrue())
	})

	It("adds and removes blocked pairs idempotently", func() {
		pair := santa.BlockedPair{Sender: p1.ID, Receiver: p2.ID}
		Expect(e.svc.Block(ctx, owner, g.ID, pair)).To(Succeed())
		Expect(e.svc.Block(ctx, owner, g.ID, pair)).To(Succeed())
		Expect(members()[0].Blocked).To(Equal([]int64{p2.ID}))
		Expect(members()[1].Blocked).To(BeEmpty(), "blocking is one-directional")

		Expect(e.svc.Unblock(ctx, owner, g.ID, pair)).To(Succeed())
		Expect(e.svc.Unblock(ctx, owner, g.ID, pair)).To(Succeed())
		Expect(members()[0].Blocked).To(BeEmpty())
	})

	It("rejects self-blocks, outsiders and non-organizers", func() {
		Expect(kindOf(e.svc.Block(ctx, owner, g.ID, santa.BlockedPair{Sender: p1.ID, Receiver: p1.ID}))).To(Equal(santa.Invalid))
		outsider := e.bare(50)
		Expect(kindOf(e.svc.Block(ctx, owner, g.ID, santa.BlockedPair{Sender: p1.ID, Receiver: outsider.ID}))).To(Equal(santa.Invalid))
		Expect(kindOf(e.svc.Block(ctx, owner, g.ID, santa.BlockedPair{Sender: outsider.ID, Receiver: p1.ID}))).To(Equal(santa.Invalid))
		Expect(kindOf(e.svc.Block(ctx, p1, g.ID, santa.BlockedPair{Sender: p1.ID, Receiver: p2.ID}))).To(Equal(santa.Forbidden))
		Expect(kindOf(e.svc.Unblock(ctx, p1, g.ID, santa.BlockedPair{Sender: p1.ID, Receiver: p2.ID}))).To(Equal(santa.Forbidden))
	})

	It("removes a member with their blocked pairs and tells them", func() {
		Expect(e.svc.Block(ctx, owner, g.ID, santa.BlockedPair{Sender: p1.ID, Receiver: p2.ID})).To(Succeed())
		Expect(e.svc.Block(ctx, owner, g.ID, santa.BlockedPair{Sender: p2.ID, Receiver: p1.ID})).To(Succeed())
		Expect(e.svc.Block(ctx, owner, g.ID, santa.BlockedPair{Sender: p1.ID, Receiver: owner.ID})).To(Succeed())

		Expect(e.svc.RemoveMember(ctx, owner, g.ID, p2.ID)).To(Succeed())
		Expect(e.rec.take()).To(Equal([]note{{User: p2.ID, Text: "Организатор исключил вас из игры «Party»."}}))

		list := members()
		Expect(list).NotTo(ContainElement(HaveField("ID", p2.ID)))
		Expect(list[0].Blocked).To(Equal([]int64{owner.ID}), "only pairs with the removed member are dropped")

		_, err := e.svc.Game(ctx, p2, g.ID)
		Expect(kindOf(err)).To(Equal(santa.Forbidden))
		Expect(kindOf(e.svc.RemoveMember(ctx, owner, g.ID, p2.ID))).To(Equal(santa.Invalid))
	})

	It("lets the organizer leave without notifying themselves", func() {
		Expect(e.svc.RemoveMember(ctx, owner, g.ID, owner.ID)).To(Succeed())
		Expect(e.rec.take()).To(BeEmpty())
		own, err := e.svc.Game(ctx, owner, g.ID)
		Expect(err).NotTo(HaveOccurred(), "the organizer still sees the game")
		Expect(own.IsMember).To(BeFalse())
	})

	It("forbids changing the line-up after the draw", func() {
		Expect(e.svc.RemoveMember(ctx, owner, g.ID, p3.ID)).To(Succeed())
		_, err := e.svc.Draw(ctx, owner, g.ID, santa.DrawGame{})
		Expect(err).NotTo(HaveOccurred())
		Expect(kindOf(e.svc.RemoveMember(ctx, owner, g.ID, p1.ID))).To(Equal(santa.Conflict))
		Expect(kindOf(e.svc.Block(ctx, owner, g.ID, santa.BlockedPair{Sender: p1.ID, Receiver: p2.ID}))).To(Equal(santa.Conflict))
		Expect(kindOf(e.svc.Unblock(ctx, owner, g.ID, santa.BlockedPair{Sender: p1.ID, Receiver: p2.ID}))).To(Equal(santa.Conflict))
	})
})
