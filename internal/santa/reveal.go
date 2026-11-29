package santa

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/DmitryKolbin/santa-tg-web/internal/store"
)

// Bot button data prefixes. The thread key follows the colon.
const (
	buttonReveal   = "reveal:"
	buttonSecret   = "secret:"
	buttonReceived = "received:"
)

type RevealAnswer struct {
	Reveal bool `json:"reveal"`
}

type RevealState struct {
	Reveal string `json:"reveal"`
}

func revealedText(game, santa string) string {
	return "Ваш Тайный Санта в игре «" + game + "»: " + santa + "."
}

func receivedButton(thread string) Button {
	return Button{Text: "Подарок получен", Data: buttonReceived + thread}
}

// activeThread loads a thread of the current draw round the actor takes part in.
func activeThread(ctx context.Context, db *store.Store, actor int64, key string) (store.ThreadView, error) {
	t, err := threadFor(ctx, db, actor, key)
	if err == nil && readOnly(t.Started, t.CurrentRound, t.Round) {
		return t, conflict("Этот диалог доступен только для чтения")
	}
	return t, err
}

// RequestReveal lets the receiver ask their santa to disclose themselves. The
// santa answers with bot buttons or in the app. A declined request is final.
func (s *Service) RequestReveal(ctx context.Context, actor Actor, key string) (RevealState, error) {
	var result RevealState
	err := s.write(ctx, func(tx *store.Store, n *notes) error {
		t, err := activeThread(ctx, tx, actor.ID, key)
		if err != nil {
			return err
		}
		if actor.ID != t.ReceiverID {
			return forbidden()
		}
		switch t.Reveal {
		case store.RevealDone:
			result.Reveal = t.Reveal
			return nil
		case store.RevealRequested:
			return conflict("Запрос уже отправлен Санте")
		case store.RevealDeclined:
			return conflict("Санта решил остаться тайным")
		}
		if err := tx.SaveReveal(ctx, t.Thread, store.RevealRequested); err != nil {
			return err
		}
		result.Reveal = store.RevealRequested
		n.add(t.SenderID, "Ваш получатель в игре «"+t.GameName+"» хочет узнать, кто его Тайный Санта. Рассказать?",
			Button{Text: "Рассказать", Data: buttonReveal + t.Thread},
			Button{Text: "Остаться тайным", Data: buttonSecret + t.Thread})
		return nil
	})
	return result, err
}

// AnswerReveal lets the santa disclose themselves at any time, or decline a
// pending request of the receiver.
func (s *Service) AnswerReveal(ctx context.Context, actor Actor, key string, input RevealAnswer) (RevealState, error) {
	var result RevealState
	err := s.write(ctx, func(tx *store.Store, n *notes) error {
		t, err := activeThread(ctx, tx, actor.ID, key)
		if err != nil {
			return err
		}
		if actor.ID != t.SenderID {
			return forbidden()
		}
		result.Reveal = t.Reveal
		if t.Reveal == store.RevealDone {
			if !input.Reveal {
				return conflict("Вы уже рассказали, кто вы")
			}
			return nil
		}
		if !input.Reveal {
			if t.Reveal != store.RevealRequested {
				return conflict("Получатель не спрашивал, кто его Санта")
			}
			result.Reveal = store.RevealDeclined
			n.add(t.ReceiverID, "Тайный Санта в игре «"+t.GameName+"» решил пока остаться тайным.")
			return tx.SaveReveal(ctx, t.Thread, store.RevealDeclined)
		}
		result.Reveal = store.RevealDone
		n.add(t.ReceiverID, revealedText(t.GameName, t.SenderName))
		return tx.SaveReveal(ctx, t.Thread, store.RevealDone)
	})
	return result, err
}

// Press handles a bot button and returns the text to show to the user.
func (s *Service) Press(ctx context.Context, actor Actor, data string) string {
	var err error
	var done string
	switch {
	case strings.HasPrefix(data, buttonReveal):
		_, err = s.AnswerReveal(ctx, actor, strings.TrimPrefix(data, buttonReveal), RevealAnswer{Reveal: true})
		done = "Получатель узнает, кто вы"
	case strings.HasPrefix(data, buttonSecret):
		_, err = s.AnswerReveal(ctx, actor, strings.TrimPrefix(data, buttonSecret), RevealAnswer{Reveal: false})
		done = "Вы остаётесь тайным"
	case strings.HasPrefix(data, buttonReceived):
		_, err = s.SetReceived(ctx, actor, strings.TrimPrefix(data, buttonReceived), SetReceived{Received: true})
		done = "Отметили, что подарок получен"
	default:
		return "Кнопка устарела. Откройте приложение."
	}
	var serviceError Error
	switch {
	case err == nil:
		return done
	case isNoRows(err):
		return "Диалог не найден"
	case errors.As(err, &serviceError):
		return serviceError.Text
	default:
		slog.Warn("bot button failed", "error", err)
		return "Не получилось. Попробуйте в приложении."
	}
}
