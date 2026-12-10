package santa_test

import (
	"strings"

	"github.com/DmitryKolbin/santa-tg-web/internal/santa"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Profile", func() {
	var e *env
	BeforeEach(func() { e = newEnv() })

	It("trims text, deduplicates destinations and keeps the Telegram name", func() {
		a := e.bare(1)
		saved, err := e.svc.SaveProfile(ctx, a, santa.SaveProfile{Address: "  Main st  ", Wishlist: "\nBooks\t", Location: "a", Destinations: []string{"b", "a", "b"}})
		Expect(err).NotTo(HaveOccurred())
		Expect(saved).To(Equal(santa.Profile{Name: a.Name, Address: "Main st", Wishlist: "Books", Location: "a", Destinations: []string{"b", "a"}}))

		loaded, err := e.svc.Profile(ctx, a)
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded).To(Equal(saved))
	})

	It("allows clearing the questionnaire", func() {
		a := e.user(1, "a", "a")
		saved, err := e.svc.SaveProfile(ctx, a, santa.SaveProfile{})
		Expect(err).NotTo(HaveOccurred())
		Expect(saved.Location).To(BeEmpty())
		Expect(saved.Destinations).To(BeEmpty())
	})

	DescribeTable("rejects invalid questionnaires",
		func(input santa.SaveProfile) {
			a := e.user(1, "a", "a")
			_, err := e.svc.SaveProfile(ctx, a, input)
			Expect(kindOf(err)).To(Equal(santa.Invalid))
			profile, err := e.svc.Profile(ctx, a)
			Expect(err).NotTo(HaveOccurred())
			Expect(profile.Address).To(Equal("Street " + a.Name), "rejected input was stored")
		},
		Entry("address too long", santa.SaveProfile{Address: strings.Repeat("я", santa.MaxAddress+1)}),
		Entry("wishlist too long", santa.SaveProfile{Wishlist: strings.Repeat("я", santa.MaxText+1)}),
		Entry("unknown location", santa.SaveProfile{Location: "mars"}),
		Entry("unknown destination", santa.SaveProfile{Location: "a", Destinations: []string{"a", "mars"}}),
	)

	It("counts length in characters, not bytes", func() {
		a := e.bare(1)
		_, err := e.svc.SaveProfile(ctx, a, santa.SaveProfile{Address: strings.Repeat("я", santa.MaxAddress), Wishlist: strings.Repeat("я", santa.MaxText)})
		Expect(err).NotTo(HaveOccurred())
	})

	It("notifies santas of running draws only when the address or wishlist changes", func() {
		owner := e.bare(9)
		p1, p2, p3 := e.user(1, "a", "a"), e.user(2, "a", "a"), e.user(3, "a", "a")
		g := e.drawn(owner, p1, p2, p3)
		santaOf1 := e.threadOf(p1, g.ID, "santa")
		Expect(santaOf1.Key).NotTo(BeEmpty())

		_, err := e.svc.SaveProfile(ctx, p1, santa.SaveProfile{Address: "Street " + p1.Name, Wishlist: "Socks", Location: "a", Destinations: []string{"a", "b"}})
		Expect(err).NotTo(HaveOccurred())
		Expect(e.rec.take()).To(BeEmpty(), "destinations change is not relevant to the santa")

		_, err = e.svc.SaveProfile(ctx, p1, santa.SaveProfile{Address: "Street " + p1.Name, Wishlist: "Gloves", Location: "a", Destinations: []string{"a"}})
		Expect(err).NotTo(HaveOccurred())
		notes := e.rec.take()
		Expect(notes).To(HaveLen(1))
		Expect(notes[0].User).NotTo(Equal(p1.ID))
		Expect(notes[0].Text).To(ContainSubstring("«Winter»"))

		Expect(e.svc.FinishGame(ctx, owner, g.ID)).To(Succeed())
		e.rec.take()
		_, err = e.svc.SaveProfile(ctx, p1, santa.SaveProfile{Address: "Archived st", Wishlist: "Gloves", Location: "a", Destinations: []string{"a"}})
		Expect(err).NotTo(HaveOccurred())
		Expect(e.rec.take()).To(BeEmpty(), "santas of an archived game were notified")
		Expect(e.svc.ReopenGame(ctx, owner, g.ID)).To(Succeed())

		Expect(e.svc.ResetGame(ctx, owner, g.ID)).To(Succeed())
		e.rec.take()
		_, err = e.svc.SaveProfile(ctx, p1, santa.SaveProfile{Address: "Elsewhere", Wishlist: "Gloves", Location: "a", Destinations: []string{"a"}})
		Expect(err).NotTo(HaveOccurred())
		Expect(e.rec.take()).To(BeEmpty(), "santas of a reset draw were notified")
	})
})
