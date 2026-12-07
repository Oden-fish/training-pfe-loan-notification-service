package mail

import (
	"encoding/base64"
	"io"
	"mime"
	netmail "net/mail"
	"strings"
	"testing"
	"time"
)

func TestMessage(t *testing.T) {
	s := Sender{From: "from@example.com", To: "to@example.com"}
	body := strings.Repeat("審査結果のお知らせ。", 20)

	msg, err := netmail.ReadMessage(strings.NewReader(string(s.message("お知らせ", body, time.Now()))))
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}

	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil {
		t.Fatalf("decode subject: %v", err)
	}
	if subject != "お知らせ" {
		t.Errorf("subject = %q", subject)
	}
	if got := msg.Header.Get("To"); got != "to@example.com" {
		t.Errorf("To = %q", got)
	}
	got, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, msg.Body))
	if err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if string(got) != body {
		t.Errorf("body = %q, want %q", got, body)
	}
}

func TestNotifyReturnsErrorWhenServerIsDown(t *testing.T) {
	s := Sender{Addr: "127.0.0.1:1", From: "from@example.com", To: "to@example.com"}
	if err := s.Notify(t.Context(), "subject", "body"); err == nil {
		t.Fatal("want an error")
	}
}
