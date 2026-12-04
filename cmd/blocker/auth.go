package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
	"golang.org/x/term"
)

var stdin = bufio.NewReader(os.Stdin)

// terminalAuth — вход в существующий аккаунт через терминал.
type terminalAuth struct {
	phone string
	// connected закрывается, когда Telegram ответил на первый запрос.
	connected chan struct{}
	once      *sync.Once
}

func newTerminalAuth(phone string) terminalAuth {
	return terminalAuth{phone: phone, connected: make(chan struct{}), once: &sync.Once{}}
}

func (a terminalAuth) markConnected() {
	a.once.Do(func() {
		close(a.connected)
		fmt.Println("Связь с Telegram есть.")
	})
}

func (a terminalAuth) Phone(context.Context) (string, error) {
	if a.phone != "" {
		fmt.Printf("Запрашиваю код для %s…\n", a.phone)
		return a.phone, nil
	}
	return prompt("Номер телефона в международном формате (+7...): ")
}

func (terminalAuth) Code(_ context.Context, sent *tg.AuthSentCode) (string, error) {
	fmt.Println(describeSentCode(sent.Type))
	return prompt("Введите код и нажмите Enter: ")
}

func (terminalAuth) Password(context.Context) (string, error) {
	fmt.Print("\nНа аккаунте включена двухэтапная аутентификация.\nПароль (символы не отображаются): ")
	if term.IsTerminal(int(os.Stdin.Fd())) {
		pwd, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		return strings.TrimSpace(string(pwd)), err
	}
	return prompt("")
}

func (terminalAuth) AcceptTermsOfService(_ context.Context, tos tg.HelpTermsOfService) error {
	return &auth.SignUpRequired{TermsOfService: tos}
}

func (terminalAuth) SignUp(context.Context) (auth.UserInfo, error) {
	return auth.UserInfo{}, errors.New("на этот номер нет аккаунта Telegram: регистрация не поддерживается")
}

func describeSentCode(t tg.AuthSentCodeTypeClass) string {
	switch t.(type) {
	case *tg.AuthSentCodeTypeApp:
		return "\nКод отправлен в Telegram на другом вашем устройстве: чат «Telegram» с синей галочкой.\n" +
			"Если он не пришёл, прервите (Ctrl+C) и войдите по QR-коду: blocker login"
	case *tg.AuthSentCodeTypeSMS, *tg.AuthSentCodeTypeFirebaseSMS, *tg.AuthSentCodeTypeSMSWord, *tg.AuthSentCodeTypeSMSPhrase:
		return "\nКод отправлен по SMS."
	case *tg.AuthSentCodeTypeCall:
		return "\nКод продиктуют в телефонном звонке."
	case *tg.AuthSentCodeTypeFlashCall, *tg.AuthSentCodeTypeMissedCall:
		return "\nПоступит звонок: код — последние цифры номера, с которого звонят."
	case *tg.AuthSentCodeTypeEmailCode:
		return "\nКод отправлен на электронную почту, привязанную к аккаунту."
	case *tg.AuthSentCodeTypeFragmentSMS:
		return "\nКод отправлен через Fragment."
	}
	return "\nКод отправлен."
}

func prompt(text string) (string, error) {
	fmt.Print(text)
	line, err := stdin.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimSpace(line), nil
}
