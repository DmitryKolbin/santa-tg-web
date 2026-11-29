package telegram_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/DmitryKolbin/santa-tg-web/internal/santa"
	"github.com/DmitryKolbin/santa-tg-web/internal/telegram"
	telegrammocks "github.com/DmitryKolbin/santa-tg-web/mocks/internal_/telegram"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/stretchr/testify/mock"
)

const testToken = "123:test-secret"

func TestBot(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Telegram Bot Suite")
}

func telegramResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewBufferString(body)), Header: make(http.Header)}
}

var _ = Describe("Telegram bot", func() {
	It("configures the Mini App and handles failed delivery", func() {
		client := telegrammocks.NewHTTPClient(GinkgoT())
		delivered := make(chan map[string]any, 1)
		configured := map[string]bool{}
		polls := 0
		client.EXPECT().Do(mock.Anything).RunAndReturn(func(req *http.Request) (*http.Response, error) {
			method := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
			var body map[string]any
			_ = json.NewDecoder(req.Body).Decode(&body)
			switch method {
			case "getMe":
				return telegramResponse(http.StatusOK, `{"ok":true,"result":{"username":"test_bot"}}`), nil
			case "setChatMenuButton", "setMyCommands":
				configured[method] = true
				if method == "setChatMenuButton" {
					button := body["menu_button"].(map[string]any)
					if button["type"] != "web_app" {
						return nil, errors.New("wrong menu type")
					}
				}
				return telegramResponse(http.StatusOK, `{"ok":true,"result":true}`), nil
			case "getUpdates":
				polls++
				if polls == 1 {
					return telegramResponse(http.StatusOK, `{"ok":true,"result":[{"update_id":1,"message":{"text":"/start","chat":{"id":42,"type":"private"}}}]}`), nil
				}
				<-req.Context().Done()
				return nil, req.Context().Err()
			case "sendMessage":
				delivered <- body
				return telegramResponse(http.StatusForbidden, `{"ok":false,"error_code":403}`), nil
			default:
				return nil, errors.New("unexpected Telegram method: " + method)
			}
		})

		bot := telegram.NewBotWithClient(testToken, "https://app.example", client)
		ctx, cancel := context.WithCancel(context.Background())
		DeferCleanup(cancel)

		name, err := bot.Configure(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(name).To(Equal("test_bot"))
		Expect(configured).To(HaveKeyWithValue("setChatMenuButton", true))
		Expect(configured).To(HaveKeyWithValue("setMyCommands", true))

		done := make(chan struct{})
		go func() {
			defer GinkgoRecover()
			bot.Run(ctx)
			close(done)
		}()
		var body map[string]any
		Eventually(delivered, 3*time.Second).Should(Receive(&body))
		Expect(body).To(HaveKeyWithValue("chat_id", BeNumerically("==", 42)))
		Expect(body).To(HaveKey("reply_markup"))
		cancel()
		Eventually(done, 3*time.Second).Should(BeClosed())
	})

	It("sends action buttons and handles their presses", func() {
		client := telegrammocks.NewHTTPClient(GinkgoT())
		calls := make(chan map[string]any, 8)
		polls := 0
		client.EXPECT().Do(mock.Anything).RunAndReturn(func(req *http.Request) (*http.Response, error) {
			method := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
			body := map[string]any{}
			_ = json.NewDecoder(req.Body).Decode(&body)
			switch method {
			case "getUpdates":
				polls++
				Expect(body["allowed_updates"]).To(ContainElement("callback_query"))
				if polls == 1 {
					return telegramResponse(http.StatusOK, `{"ok":true,"result":[{"update_id":5,"callback_query":{"id":"q1","data":"reveal:t1","from":{"id":7,"first_name":"Ann","last_name":"Lee"},"message":{"message_id":11,"chat":{"id":7}}}}]}`), nil
				}
				<-req.Context().Done()
				return nil, req.Context().Err()
			case "sendMessage", "answerCallbackQuery", "editMessageReplyMarkup":
				body["method"] = method
				calls <- body
				return telegramResponse(http.StatusOK, `{"ok":true,"result":true}`), nil
			default:
				return nil, errors.New("unexpected Telegram method: " + method)
			}
		})
		bot := telegram.NewBotWithClient(testToken, "https://app.example", client)
		pressed := make(chan string, 1)
		bot.Handle(presserFunc(func(actor santa.Actor, data string) string {
			pressed <- actor.Name + "|" + data
			return "Готово"
		}))
		ctx, cancel := context.WithCancel(context.Background())
		DeferCleanup(cancel)
		done := make(chan struct{})
		go func() {
			defer GinkgoRecover()
			bot.Run(ctx)
			close(done)
		}()

		Eventually(pressed, 3*time.Second).Should(Receive(Equal("Ann Lee|reveal:t1")))
		var body map[string]any
		Eventually(calls, 3*time.Second).Should(Receive(&body))
		Expect(body).To(HaveKeyWithValue("method", "answerCallbackQuery"))
		Expect(body).To(HaveKeyWithValue("text", "Готово"))
		Eventually(calls, 3*time.Second).Should(Receive(&body))
		Expect(body).To(HaveKeyWithValue("method", "editMessageReplyMarkup"))
		Expect(body["reply_markup"]).To(HaveKeyWithValue("inline_keyboard", HaveLen(1)), "action buttons kept")

		bot.Notify(7, "Рассказать?", santa.Button{Text: "Да", Data: "reveal:t1"}, santa.Button{Text: "Нет", Data: "secret:t1"})
		Eventually(calls, 3*time.Second).Should(Receive(&body))
		Expect(body).To(HaveKeyWithValue("method", "sendMessage"))
		rows := body["reply_markup"].(map[string]any)["inline_keyboard"].([]any)
		Expect(rows).To(HaveLen(2))
		Expect(rows[0]).To(ConsistOf(
			HaveKeyWithValue("callback_data", "reveal:t1"),
			HaveKeyWithValue("callback_data", "secret:t1"),
		))
		Expect(rows[1]).To(ConsistOf(HaveKey("web_app")))
		cancel()
		Eventually(done, 3*time.Second).Should(BeClosed())
	})
})

type presserFunc func(santa.Actor, string) string

func (f presserFunc) Press(_ context.Context, actor santa.Actor, data string) string {
	return f(actor, data)
}
