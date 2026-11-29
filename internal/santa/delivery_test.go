package santa_test

import (
	"strings"

	"github.com/DmitryKolbin/santa-tg-web/internal/santa"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Delivery", func() {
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

	track := func(a santa.Actor, number string) error {
		_, err := e.svc.SaveTracking(ctx, a, key, santa.SaveTracking{TrackingNumber: number})
		return err
	}

	It("lets only the santa set the tracking number", func() {
		Expect(kindOf(track(recipient, "RU1"))).To(Equal(santa.Forbidden))
		Expect(kindOf(track(owner, "RU1"))).To(Equal(santa.Forbidden))
		Expect(kindOf(track(giver, "   "))).To(Equal(santa.Invalid))
		Expect(kindOf(track(giver, strings.Repeat("1", santa.MaxTracking+1)))).To(Equal(santa.Invalid))
		Expect(e.rec.take()).To(BeEmpty())
	})

	It("tells the receiver about new and changed numbers only", func() {
		saved, err := e.svc.SaveTracking(ctx, giver, key, santa.SaveTracking{TrackingNumber: " RU1 "})
		Expect(err).NotTo(HaveOccurred())
		Expect(saved.TrackingNumber).To(Equal("RU1"))
		Expect(e.rec.take()).To(Equal([]note{{User: recipient.ID, Text: "Ваш Тайный Санта добавил трек-номер подарка в игре «Winter»: RU1"}}))

		Expect(track(giver, "RU1")).To(Succeed())
		Expect(e.rec.take()).To(BeEmpty(), "unchanged number re-notified")

		Expect(track(giver, "RU2")).To(Succeed())
		Expect(e.rec.take()).To(ConsistOf(HaveField("Text", ContainSubstring("изменил трек-номер"))))

		Expect(e.threadOf(recipient, g.ID, "santa").TrackingNumber).To(Equal("RU2"))
	})

	It("lets only the receiver confirm and withdraw receipt", func() {
		_, err := e.svc.SetReceived(ctx, giver, key, santa.SetReceived{Received: true})
		Expect(kindOf(err)).To(Equal(santa.Forbidden))

		result, err := e.svc.SetReceived(ctx, recipient, key, santa.SetReceived{Received: false})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.Received).To(BeFalse())
		Expect(e.rec.take()).To(BeEmpty(), "no-op confirmation notified the santa")

		result, err = e.svc.SetReceived(ctx, recipient, key, santa.SetReceived{Received: true})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.Received).To(BeTrue())
		Expect(e.rec.take()).To(Equal([]note{{User: giver.ID, Text: recipient.Name + " подтвердил(а) получение подарка в игре «Winter»."}}))
		Expect(e.threadOf(giver, g.ID, "receiver").Received).To(BeTrue())

		Expect(kindOf(track(giver, "RU3"))).To(Equal(santa.Conflict), "tracking changed after receipt")

		_, err = e.svc.SetReceived(ctx, recipient, key, santa.SetReceived{Received: false})
		Expect(err).NotTo(HaveOccurred())
		Expect(e.rec.take()).To(ConsistOf(HaveField("Text", ContainSubstring("отменил(а)"))))
		Expect(track(giver, "RU3")).To(Succeed())
	})

	It("keeps the tracking number when receipt is confirmed", func() {
		Expect(track(giver, "RU1")).To(Succeed())
		_, err := e.svc.SetReceived(ctx, recipient, key, santa.SetReceived{Received: true})
		Expect(err).NotTo(HaveOccurred())
		thread := e.threadOf(giver, g.ID, "receiver")
		Expect(thread.TrackingNumber).To(Equal("RU1"))
		Expect(thread.Received).To(BeTrue())
	})

	It("rejects unknown threads", func() {
		_, err := e.svc.SaveTracking(ctx, giver, "missing", santa.SaveTracking{TrackingNumber: "RU1"})
		Expect(err).To(HaveOccurred())
		_, err = e.svc.SetReceived(ctx, recipient, "missing", santa.SetReceived{Received: true})
		Expect(err).To(HaveOccurred())
	})
})
