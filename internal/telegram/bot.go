package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/DmitryKolbin/santa-tg-web/internal/santa"
)

type Bot struct {
	token, appURL string
	client        HTTPClient
	queue         chan notification
	presser       Presser
}

// Presser handles inline buttons attached to notifications.
type Presser interface {
	Press(ctx context.Context, actor santa.Actor, data string) string
}

type HTTPClient interface {
	Do(*http.Request) (*http.Response, error)
}

type notification struct {
	user    int64
	text    string
	buttons []santa.Button
}

func NewBot(token, appURL string) *Bot {
	return NewBotWithClient(token, appURL, &http.Client{Timeout: 40 * time.Second})
}

func NewBotWithClient(token, appURL string, client HTTPClient) *Bot {
	return &Bot{token: token, appURL: appURL, client: client, queue: make(chan notification, 512)}
}

func (b *Bot) call(ctx context.Context, method string, input, output any) error {
	payload, err := json.Marshal(input)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.telegram.org/bot"+b.token+"/"+method, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("telegram request: invalid configuration")
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := b.client.Do(req)
	if err != nil {
		return fmt.Errorf("telegram %s: transport unavailable", method)
	}
	defer res.Body.Close()
	var envelope struct {
		OK        bool            `json:"ok"`
		Result    json.RawMessage `json:"result"`
		ErrorCode int             `json:"error_code"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&envelope); err != nil {
		return fmt.Errorf("telegram %s: invalid response", method)
	}
	if !envelope.OK {
		return fmt.Errorf("telegram %s: code %d", method, envelope.ErrorCode)
	}
	if output != nil {
		return json.Unmarshal(envelope.Result, output)
	}
	return nil
}
func (b *Bot) Configure(ctx context.Context) (string, error) {
	var user struct {
		Username string `json:"username"`
	}
	if err := b.call(ctx, "getMe", struct{}{}, &user); err != nil {
		return "", err
	}
	if err := b.call(ctx, "setChatMenuButton", map[string]any{"menu_button": map[string]any{"type": "web_app", "text": "Открыть Санту", "web_app": map[string]string{"url": b.appURL}}}, nil); err != nil {
		return "", err
	}
	err := b.call(ctx, "setMyCommands", map[string]any{"commands": []map[string]string{{"command": "start", "description": "Открыть Secret Santa"}, {"command": "help", "description": "Как пользоваться"}}}, nil)
	return user.Username, err
}

// ponytail: notifications are best effort and queued in memory; use a durable
// outbox if retries across restarts become a requirement.
func (b *Bot) Notify(user int64, text string, buttons ...santa.Button) {
	select {
	case b.queue <- notification{user, text, buttons}:
	default:
		slog.Warn("notification queue full")
	}
}

// Handle sets the receiver of button presses. Call it before Run.
func (b *Bot) Handle(p Presser) { b.presser = p }

// keyboard puts the buttons in one row above the button that opens the app.
func (b *Bot) keyboard(buttons []santa.Button) map[string]any {
	rows := [][]any{}
	if len(buttons) > 0 {
		row := []any{}
		for _, button := range buttons {
			row = append(row, map[string]any{"text": button.Text, "callback_data": button.Data})
		}
		rows = append(rows, row)
	}
	rows = append(rows, []any{map[string]any{"text": "Открыть Secret Santa", "web_app": map[string]string{"url": b.appURL}}})
	return map[string]any{"inline_keyboard": rows}
}

func (b *Bot) send(ctx context.Context, n notification) error {
	return b.call(ctx, "sendMessage", map[string]any{"chat_id": n.user, "text": n.text, "reply_markup": b.keyboard(n.buttons)}, nil)
}

type callbackQuery struct {
	ID   string `json:"id"`
	Data string `json:"data"`
	From struct {
		ID        int64  `json:"id"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
	} `json:"from"`
	Message *struct {
		ID   int64 `json:"message_id"`
		Chat struct {
			ID int64 `json:"id"`
		} `json:"chat"`
	} `json:"message"`
}

// press runs the button action, shows its result and removes the action
// buttons so the message cannot be answered twice.
func (b *Bot) press(ctx context.Context, q callbackQuery) {
	text := "Кнопка устарела. Откройте приложение."
	if b.presser != nil {
		name := strings.TrimSpace(q.From.FirstName + " " + q.From.LastName)
		text = b.presser.Press(ctx, santa.Actor{ID: q.From.ID, Name: name}, q.Data)
	}
	if err := b.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": q.ID, "text": text, "show_alert": true}, nil); err != nil {
		slog.Warn("callback answer failed", "error", err)
	}
	if q.Message == nil {
		return
	}
	if err := b.call(ctx, "editMessageReplyMarkup", map[string]any{"chat_id": q.Message.Chat.ID, "message_id": q.Message.ID, "reply_markup": b.keyboard(nil)}, nil); err != nil {
		slog.Warn("callback keyboard update failed", "error", err)
	}
}
func (b *Bot) Run(ctx context.Context) {
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case n := <-b.queue:
				if err := b.send(ctx, n); err != nil && ctx.Err() == nil {
					slog.Warn("notification failed", "error", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(50 * time.Millisecond):
				}
			}
		}
	}()
	offset := int64(0)
	for ctx.Err() == nil {
		var updates []struct {
			ID      int64 `json:"update_id"`
			Message *struct {
				Text string `json:"text"`
				Chat struct {
					ID   int64  `json:"id"`
					Type string `json:"type"`
				} `json:"chat"`
			} `json:"message"`
			CallbackQuery *callbackQuery `json:"callback_query"`
		}
		err := b.call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": 25, "allowed_updates": []string{"message", "callback_query"}}, &updates)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Warn("telegram polling failed", "error", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}
		for _, update := range updates {
			offset = update.ID + 1
			if update.CallbackQuery != nil {
				b.press(ctx, *update.CallbackQuery)
				continue
			}
			if update.Message != nil && update.Message.Chat.Type == "private" {
				b.Notify(update.Message.Chat.ID, "Анкета, игры и анонимная переписка теперь в приложении. Откройте Secret Santa кнопкой ниже.")
			}
		}
	}
}
