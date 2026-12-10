package santa_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/DmitryKolbin/santa-tg-web/internal/santa"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Chat", func() {
	var (
		e                       *env
		owner, giver, recipient santa.Actor
		g                       santa.Game
		key                     string
	)
	BeforeEach(func() {
		e = newEnv()
		owner = e.bare(9)
		giver, recipient = e.user(1, "a", "a"), e.user(2, "a", "a")
		g = e.drawn(owner, giver, recipient)
		key = e.threadOf(giver, g.ID, "receiver").Key
	})

	send := func(a santa.Actor, input santa.SendMessage) error {
		return e.svc.Send(ctx, a, key, input)
	}

	read := func(a santa.Actor, after int64) []santa.Message {
		messages, err := e.svc.Messages(ctx, a, key, after)
		Expect(err).NotTo(HaveOccurred())
		return messages
	}

	uploaded := func() []string {
		entries, err := os.ReadDir(e.uploads)
		Expect(err).NotTo(HaveOccurred())
		names := []string{}
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return names
	}

	Describe("threads", func() {
		It("hides the santa from the receiver", func() {
			santaSide := e.threadOf(giver, g.ID, "receiver")
			Expect(santaSide.CounterpartName).To(Equal(recipient.Name))
			receiverSide := e.threadOf(recipient, g.ID, "santa")
			Expect(receiverSide.CounterpartName).To(BeEmpty())
		})

		It("is closed to outsiders", func() {
			_, err := e.svc.Threads(ctx, e.bare(50), g.ID)
			Expect(kindOf(err)).To(Equal(santa.Forbidden))
			_, err = e.svc.Messages(ctx, owner, key, 0)
			Expect(kindOf(err)).To(Equal(santa.Forbidden), "organizer read a private thread")
			Expect(kindOf(send(owner, santa.SendMessage{Text: "hi"}))).To(Equal(santa.Forbidden))
		})
	})

	Describe("messages", func() {
		It("delivers both ways, notifies the counterpart and tracks unread", func() {
			Expect(send(giver, santa.SendMessage{Text: "  What do you like?  "})).To(Succeed())
			Expect(e.rec.take()).To(ConsistOf(HaveField("User", recipient.ID)))
			Expect(send(recipient, santa.SendMessage{Text: "Books"})).To(Succeed())
			Expect(e.rec.take()).To(ConsistOf(HaveField("User", giver.ID)))
			Expect(send(giver, santa.SendMessage{Text: "Noted"})).To(Succeed())

			Expect(e.threadOf(recipient, g.ID, "santa").UnreadCount).To(Equal(2))
			messages := read(recipient, 0)
			Expect(messages).To(HaveLen(3))
			Expect(messages[0].Text).To(Equal("What do you like?"))
			Expect(messages[0].Mine).To(BeFalse())
			Expect(messages[1].Mine).To(BeTrue())
			Expect(e.threadOf(recipient, g.ID, "santa").UnreadCount).To(BeZero())
			Expect(e.threadOf(giver, g.ID, "receiver").UnreadCount).To(Equal(1))

			Expect(read(recipient, messages[1].ID)).To(HaveLen(1))
			Expect(read(recipient, messages[2].ID)).To(BeEmpty())
		})

		It("does not mark later messages read when paging an older cursor", func() {
			Expect(send(giver, santa.SendMessage{Text: "one"})).To(Succeed())
			Expect(send(giver, santa.SendMessage{Text: "two"})).To(Succeed())
			all := read(recipient, 0)
			Expect(send(giver, santa.SendMessage{Text: "three"})).To(Succeed())
			Expect(read(recipient, all[0].ID)).To(HaveLen(2))
			Expect(e.threadOf(recipient, g.ID, "santa").UnreadCount).To(BeZero())
			Expect(read(recipient, 0)).To(HaveLen(3), "reading again keeps the read marker")
			Expect(e.threadOf(recipient, g.ID, "santa").UnreadCount).To(BeZero())
		})

		It("rejects empty and oversized messages", func() {
			Expect(kindOf(send(giver, santa.SendMessage{Text: " \n "}))).To(Equal(santa.Invalid))
			Expect(kindOf(send(giver, santa.SendMessage{Text: strings.Repeat("я", santa.MaxText+1)}))).To(Equal(santa.Invalid))
			Expect(send(giver, santa.SendMessage{Text: strings.Repeat("я", santa.MaxText)})).To(Succeed())
		})

		It("turns threads of a reset draw read-only", func() {
			Expect(send(giver, santa.SendMessage{Text: "before"})).To(Succeed())
			Expect(e.svc.ResetGame(ctx, owner, g.ID)).To(Succeed())
			e.rec.take()
			Expect(e.threadOf(giver, g.ID, "receiver").ReadOnly).To(BeTrue())
			Expect(kindOf(send(giver, santa.SendMessage{Text: "after"}))).To(Equal(santa.Conflict))
			Expect(kindOf(send(giver, santa.SendMessage{File: upload("a.txt", []byte("x"))}))).To(Equal(santa.Conflict))
			Expect(uploaded()).To(BeEmpty(), "attachment of a rejected message stayed on disk")
			Expect(read(recipient, 0)).To(HaveLen(1), "old messages stay readable")
			Expect(e.rec.take()).To(BeEmpty())
		})

		It("keeps archived games chatting", func() {
			Expect(e.svc.FinishGame(ctx, owner, g.ID)).To(Succeed())
			Expect(send(giver, santa.SendMessage{Text: "Merry Christmas"})).To(Succeed())
		})
	})

	Describe("attachments", func() {
		It("stores a file with a safe name and lets only the pair download it", func() {
			Expect(send(giver, santa.SendMessage{File: upload(`..\..\secret/../photo.png`, []byte("\x89PNG\r\n\x1a\n0000"))})).To(Succeed())
			messages := read(recipient, 0)
			Expect(messages).To(HaveLen(1))
			Expect(messages[0].Text).To(BeEmpty())
			Expect(messages[0].FileName).To(Equal("photo.png"))
			Expect(messages[0].FileType).To(Equal("image/png"))

			download, err := e.svc.File(ctx, recipient, messages[0].FileKey)
			Expect(err).NotTo(HaveOccurred())
			Expect(download.MIME).To(Equal("image/png"))
			Expect(filepath.Dir(download.Path)).To(Equal(e.uploads))
			content, err := os.ReadFile(download.Path)
			Expect(err).NotTo(HaveOccurred())
			Expect(content).To(HavePrefix("\x89PNG"))

			_, err = e.svc.File(ctx, giver, messages[0].FileKey)
			Expect(err).NotTo(HaveOccurred())
			_, err = e.svc.File(ctx, owner, messages[0].FileKey)
			Expect(kindOf(err)).To(Equal(santa.Forbidden))
			_, err = e.svc.File(ctx, recipient, "missing")
			Expect(err).To(MatchError(sql.ErrNoRows))
			_, err = e.svc.File(ctx, recipient, "")
			Expect(err).To(MatchError(sql.ErrNoRows), "text messages have an empty file key")
		})

		DescribeTable("downgrades content the client must not render to a download",
			func(content string) {
				Expect(send(giver, santa.SendMessage{File: upload("file", []byte(content))})).To(Succeed())
				Expect(read(recipient, 0)[0].FileType).To(Equal("application/octet-stream"))
			},
			Entry("HTML", "<!DOCTYPE html><script>alert(1)</script>"),
			Entry("SVG", `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
			Entry("plain text", "hello"),
			Entry("PDF", "%PDF-1.4\n"),
		)

		It("rejects empty, oversized and badly named files without leaving them on disk", func() {
			Expect(kindOf(send(giver, santa.SendMessage{File: upload("empty.txt", nil)}))).To(Equal(santa.Invalid))
			big := &santa.Upload{Reader: strings.NewReader("x"), Name: "big.bin", Size: santa.MaxUploadBytes + 1}
			Expect(kindOf(send(giver, santa.SendMessage{File: big}))).To(Equal(santa.Invalid))
			lying := &santa.Upload{Reader: strings.NewReader(strings.Repeat("x", santa.MaxUploadBytes+1)), Name: "lying.bin", Size: 1}
			Expect(kindOf(send(giver, santa.SendMessage{File: lying}))).To(Equal(santa.Invalid), "declared size trusted over actual size")
			Expect(kindOf(send(giver, santa.SendMessage{File: upload(strings.Repeat("я", santa.MaxFileName+1), []byte("x"))}))).To(Equal(santa.Invalid))
			Expect(kindOf(send(giver, santa.SendMessage{Text: strings.Repeat("я", santa.MaxText+1), File: upload("ok.txt", []byte("x"))}))).To(Equal(santa.Invalid))
			Expect(uploaded()).To(BeEmpty())
			Expect(read(recipient, 0)).To(BeEmpty())
		})
	})

	Describe("announcements", func() {
		It("are written by the organizer and read by members", func() {
			Expect(kindOf(e.svc.Announce(ctx, giver, g.ID, santa.Announcement{Text: "hi"}))).To(Equal(santa.Forbidden))
			Expect(kindOf(e.svc.Announce(ctx, owner, g.ID, santa.Announcement{Text: "  "}))).To(Equal(santa.Invalid))

			summary, err := e.svc.LatestAnnouncement(ctx, giver, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(summary.Latest).To(BeNil())
			Expect(summary.UnreadCount).To(BeZero())

			Expect(e.svc.Announce(ctx, owner, g.ID, santa.Announcement{Text: "Gifts by Friday"})).To(Succeed())
			Expect(e.svc.Announce(ctx, owner, g.ID, santa.Announcement{Text: "Party at 7"})).To(Succeed())
			notes := e.rec.take()
			Expect(notes).To(HaveLen(4), "two announcements to two members")
			Expect(notes[len(notes)-1].Text).To(HaveSuffix("»:\n\nParty at 7"), "the bot message carries the announcement")

			summary, err = e.svc.LatestAnnouncement(ctx, giver, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(summary.Latest.Text).To(Equal("Party at 7"))
			Expect(summary.UnreadCount).To(Equal(2))

			own, err := e.svc.LatestAnnouncement(ctx, owner, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(own.Latest.Mine).To(BeTrue())
			Expect(own.UnreadCount).To(BeZero(), "own announcements are not unread")

			list, err := e.svc.Announcements(ctx, giver, g.ID, 0)
			Expect(err).NotTo(HaveOccurred())
			Expect(list).To(HaveLen(2))
			summary, err = e.svc.LatestAnnouncement(ctx, giver, g.ID)
			Expect(err).NotTo(HaveOccurred())
			Expect(summary.UnreadCount).To(BeZero())

			_, err = e.svc.Announcements(ctx, e.bare(50), g.ID, 0)
			Expect(kindOf(err)).To(Equal(santa.Forbidden))
		})

		It("are cut to fit one Telegram message", func() {
			long := strings.Repeat("🎄", santa.MaxText)
			Expect(e.svc.Announce(ctx, owner, g.ID, santa.Announcement{Text: long})).To(Succeed())
			for _, n := range e.rec.take() {
				Expect(len(utf16.Encode([]rune(n.Text)))).To(BeNumerically("<=", 4096))
				Expect(n.Text).To(HaveSuffix("🎄…"))
			}
			list, err := e.svc.Announcements(ctx, giver, g.ID, 0)
			Expect(err).NotTo(HaveOccurred())
			Expect(list[0].Text).To(Equal(long), "the app keeps the whole text")
		})

		It("are not mixed into private threads", func() {
			Expect(e.svc.Announce(ctx, owner, g.ID, santa.Announcement{Text: "Public"})).To(Succeed())
			Expect(send(giver, santa.SendMessage{Text: "Private"})).To(Succeed())
			Expect(read(recipient, 0)).To(ConsistOf(HaveField("Text", "Private")))
			list, err := e.svc.Announcements(ctx, recipient, g.ID, 0)
			Expect(err).NotTo(HaveOccurred())
			Expect(list).To(ConsistOf(HaveField("Text", "Public")))
		})
	})
})
