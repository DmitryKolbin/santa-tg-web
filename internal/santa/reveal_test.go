package santa_test

import (
	"github.com/DmitryKolbin/santa-tg-web/internal/santa"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Revealing santas", func() {
	var (
		e                       *env
		owner, giver, recipient santa.Actor
		key                     string
		g                       santa.Game
	)
	BeforeEach(func() {
		e = newEnv()
		owner = e.bare(9)
		giver, recipient = e.user(1, "a", "a"), e.user(2, "a", "a")
		g = e.drawn(owner, giver, recipient)
		key = e.threadOf(giver, g.ID, "receiver").Key
	})

	// santaThread is the thread where recipient receives a gift from giver.
	santaThread := func() santa.Thread {
		threads, err := e.svc.Threads(ctx, recipient, g.ID)
		Expect(err).NotTo(HaveOccurred())
		for _, t := range threads {
			if t.Key == key {
				return t
			}
		}
		Fail("thread not found")
		return santa.Thread{}
	}

	It("asks the santa with bot buttons and reveals the name when they agree", func() {
		Expect(santaThread().CounterpartName).To(BeEmpty())
		_, err := e.svc.RequestReveal(ctx, giver, key)
		Expect(kindOf(err)).To(Equal(santa.Forbidden), "santa asked themselves")

		state, err := e.svc.RequestReveal(ctx, recipient, key)
		Expect(err).NotTo(HaveOccurred())
		Expect(state.Reveal).To(Equal("requested"))
		Expect(e.rec.take()).To(ConsistOf(note{User: giver.ID, Text: "Ваш получатель в игре «Winter» хочет узнать, кто его Тайный Санта. Рассказать?"}))
		buttons := e.rec.buttonsOf(giver.ID)
		Expect(buttons).To(HaveLen(2))

		_, err = e.svc.RequestReveal(ctx, recipient, key)
		Expect(kindOf(err)).To(Equal(santa.Conflict), "request sent twice")

		Expect(e.svc.Press(ctx, recipient, buttons[0].Data)).To(Equal("Нет доступа"), "receiver pressed the santa button")
		Expect(e.svc.Press(ctx, giver, buttons[0].Data)).To(Equal("Получатель узнает, кто вы"))
		Expect(e.rec.take()).To(ConsistOf(note{User: recipient.ID, Text: "Ваш Тайный Санта в игре «Winter»: " + giver.Name + "."}))
		t := santaThread()
		Expect(t.Reveal).To(Equal("revealed"))
		Expect(t.CounterpartName).To(Equal(giver.Name))

		Expect(e.svc.Press(ctx, giver, buttons[1].Data)).To(Equal("Вы уже рассказали, кто вы"))
		Expect(e.rec.take()).To(BeEmpty())
	})

	It("keeps the santa secret when they decline and refuses to ask again", func() {
		_, err := e.svc.AnswerReveal(ctx, giver, key, santa.RevealAnswer{Reveal: false})
		Expect(kindOf(err)).To(Equal(santa.Conflict), "declined without a request")

		_, err = e.svc.RequestReveal(ctx, recipient, key)
		Expect(err).NotTo(HaveOccurred())
		e.rec.take()
		Expect(e.svc.Press(ctx, giver, e.rec.buttonsOf(giver.ID)[1].Data)).To(Equal("Вы остаётесь тайным"))
		Expect(e.rec.take()).To(ConsistOf(HaveField("Text", ContainSubstring("решил пока остаться тайным"))))
		Expect(santaThread().Reveal).To(Equal("declined"))
		Expect(santaThread().CounterpartName).To(BeEmpty())

		_, err = e.svc.RequestReveal(ctx, recipient, key)
		Expect(kindOf(err)).To(Equal(santa.Conflict))

		state, err := e.svc.AnswerReveal(ctx, giver, key, santa.RevealAnswer{Reveal: true})
		Expect(err).NotTo(HaveOccurred(), "santa changed their mind")
		Expect(state.Reveal).To(Equal("revealed"))
		Expect(santaThread().CounterpartName).To(Equal(giver.Name))
	})

	It("does not reveal threads of a reset draw", func() {
		Expect(e.svc.ResetGame(ctx, owner, g.ID)).To(Succeed())
		_, err := e.svc.RequestReveal(ctx, recipient, key)
		Expect(kindOf(err)).To(Equal(santa.Conflict))
		_, err = e.svc.AnswerReveal(ctx, giver, key, santa.RevealAnswer{Reveal: true})
		Expect(kindOf(err)).To(Equal(santa.Conflict))
	})

	It("reveals every santa when a game with reveal_pairs is finished", func() {
		reveal := true
		_, err := e.svc.UpdateGame(ctx, owner, g.ID, santa.UpdateGame{RevealPairs: &reveal})
		Expect(err).NotTo(HaveOccurred(), "reveal setting changed after the draw")
		name := "Other"
		_, err = e.svc.UpdateGame(ctx, owner, g.ID, santa.UpdateGame{Name: &name})
		Expect(kindOf(err)).To(Equal(santa.Conflict), "draw settings changed after the draw")

		_, err = e.svc.AnswerReveal(ctx, giver, key, santa.RevealAnswer{Reveal: true})
		Expect(err).NotTo(HaveOccurred())
		e.rec.take()

		Expect(e.svc.FinishGame(ctx, owner, g.ID)).To(Succeed())
		notes := e.rec.take()
		Expect(notes).To(ContainElement(note{User: giver.ID, Text: "Ваш Тайный Санта в игре «Winter»: " + recipient.Name + "."}))
		Expect(notes).NotTo(ContainElement(HaveField("Text", ContainSubstring(giver.Name))), "already revealed santa announced twice")
		other := e.threadOf(giver, g.ID, "santa")
		Expect(other.CounterpartName).To(Equal(recipient.Name))
		Expect(santaThread().CounterpartName).To(Equal(giver.Name))
	})

	It("keeps santas secret when a game without reveal_pairs is finished", func() {
		Expect(e.svc.FinishGame(ctx, owner, g.ID)).To(Succeed())
		Expect(e.rec.take()).To(HaveEach(HaveField("Text", ContainSubstring("завершил игру"))))
		Expect(santaThread().CounterpartName).To(BeEmpty())
		_, err := e.svc.RequestReveal(ctx, recipient, key)
		Expect(err).NotTo(HaveOccurred(), "archived game does not accept requests")
	})

	It("confirms receipt with the button from the tracking notification", func() {
		_, err := e.svc.SaveTracking(ctx, giver, key, santa.SaveTracking{TrackingNumber: "RU1"})
		Expect(err).NotTo(HaveOccurred())
		buttons := e.rec.buttonsOf(recipient.ID)
		Expect(buttons).To(ConsistOf(HaveField("Text", "Подарок получен")))
		Expect(e.svc.Press(ctx, recipient, buttons[0].Data)).To(Equal("Отметили, что подарок получен"))
		Expect(santaThread().Received).To(BeTrue())
		Expect(e.svc.Press(ctx, recipient, "unknown")).To(ContainSubstring("устарела"))
		Expect(e.svc.Press(ctx, recipient, "received:missing")).To(Equal("Диалог не найден"))
	})
})

var _ = Describe("Leaving and handing over games", func() {
	var (
		e           *env
		owner, a, b santa.Actor
		g           santa.Game
	)
	BeforeEach(func() {
		e = newEnv()
		owner, a, b = e.user(9, "a", "a"), e.user(1, "a", "a"), e.user(2, "a", "a")
		g = e.game(owner, santa.CreateGame{Name: "Winter", AllowMutualPairs: true})
		e.join(g, owner, a, b)
	})

	It("lets a member leave before the draw and tells the organizer", func() {
		Expect(e.svc.LeaveGame(ctx, a, g.ID)).To(Succeed())
		Expect(e.rec.take()).To(ConsistOf(note{User: owner.ID, Text: a.Name + " вышел(а) из игры «Winter»."}))
		_, err := e.svc.Game(ctx, a, g.ID)
		Expect(kindOf(err)).To(Equal(santa.Forbidden))
		Expect(kindOf(e.svc.LeaveGame(ctx, a, g.ID))).To(Equal(santa.Forbidden))

		Expect(e.svc.LeaveGame(ctx, owner, g.ID)).To(Succeed(), "organizer left as a player")
		Expect(e.rec.take()).To(BeEmpty())
		game, err := e.svc.Game(ctx, owner, g.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(game.IsOwner).To(BeTrue())
		Expect(game.IsMember).To(BeFalse())
		Expect(kindOf(e.svc.LeaveGame(ctx, owner, g.ID))).To(Equal(santa.Conflict))
	})

	It("does not let members leave after the draw", func() {
		_, err := e.svc.Draw(ctx, owner, g.ID, santa.DrawGame{})
		Expect(err).NotTo(HaveOccurred())
		Expect(kindOf(e.svc.LeaveGame(ctx, a, g.ID))).To(Equal(santa.Conflict))
	})

	It("hands the organizer role to a member", func() {
		Expect(kindOf(e.svc.TransferGame(ctx, a, g.ID, santa.TransferGame{To: b.ID}))).To(Equal(santa.Forbidden))
		Expect(kindOf(e.svc.TransferGame(ctx, owner, g.ID, santa.TransferGame{To: owner.ID}))).To(Equal(santa.Invalid))
		stranger := e.user(5, "a", "a")
		Expect(kindOf(e.svc.TransferGame(ctx, owner, g.ID, santa.TransferGame{To: stranger.ID}))).To(Equal(santa.Invalid))

		Expect(e.svc.TransferGame(ctx, owner, g.ID, santa.TransferGame{To: a.ID})).To(Succeed())
		Expect(e.rec.take()).To(ConsistOf(note{User: a.ID, Text: owner.Name + " передал(а) вам роль организатора игры «Winter»."}))
		game, err := e.svc.Game(ctx, a, g.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(game.IsOwner).To(BeTrue())
		Expect(game.InviteURL).NotTo(BeEmpty())
		game, err = e.svc.Game(ctx, owner, g.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(game.IsOwner).To(BeFalse())
		_, err = e.svc.Members(ctx, owner, g.ID)
		Expect(kindOf(err)).To(Equal(santa.Forbidden))
	})
})
