package wa

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "github.com/mattn/go-sqlite3"
	"github.com/mdp/qrterminal/v3"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// Inbound is one private-chat message with optional ad/referral context.
type Inbound struct {
	Phone    string
	PushName string
	Text     string
	Ad       *AdContext
}

// AdContext is Click-to-WhatsApp / Instagram ad metadata when present.
type AdContext struct {
	Title               string
	Body                string
	SourceType          string
	SourceID            string
	SourceURL           string
	SourceApp           string
	CtwaClid            string
	Ref                 string
	GreetingMessageBody string
	ThumbnailURL        string
	MediaURL            string
	ShowAdAttribution   bool
	ContainsAutoReply   bool
}

type MessageHandler func(Inbound)

type Client struct {
	cli       *whatsmeow.Client
	onMessage MessageHandler
	container *sqlstore.Container
}

func Connect(ctx context.Context, dbPath string, onMessage MessageHandler) (*Client, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}

	dbLog := waLog.Stdout("Database", "INFO", true)
	dsn := fmt.Sprintf("file:%s?_foreign_keys=on", dbPath)
	container, err := sqlstore.New(ctx, "sqlite3", dsn, dbLog)
	if err != nil {
		return nil, fmt.Errorf("sqlstore: %w", err)
	}

	deviceStore, err := container.GetFirstDevice(ctx)
	if err != nil {
		return nil, fmt.Errorf("get device: %w", err)
	}

	clientLog := waLog.Stdout("Client", "INFO", true)
	cli := whatsmeow.NewClient(deviceStore, clientLog)
	c := &Client{cli: cli, onMessage: onMessage, container: container}
	cli.AddEventHandler(c.handleEvent)

	if cli.Store.ID == nil {
		qrChan, err := cli.GetQRChannel(ctx)
		if err != nil {
			return nil, fmt.Errorf("qr channel: %w", err)
		}
		if err := cli.Connect(); err != nil {
			return nil, fmt.Errorf("connect: %w", err)
		}
		for evt := range qrChan {
			if evt.Event == "code" {
				fmt.Println("Scan this QR with WhatsApp → Linked Devices:")
				qrterminal.GenerateHalfBlock(evt.Code, qrterminal.L, os.Stdout)
			} else {
				fmt.Println("Login event:", evt.Event)
			}
		}
	} else {
		if err := cli.Connect(); err != nil {
			return nil, fmt.Errorf("connect: %w", err)
		}
		fmt.Println("Reconnected with existing WhatsApp session")
	}

	return c, nil
}

func (c *Client) Disconnect() {
	if c.cli != nil {
		c.cli.Disconnect()
	}
	if c.container != nil {
		_ = c.container.Close()
	}
}

func (c *Client) handleEvent(raw any) {
	switch evt := raw.(type) {
	case *events.Message:
		c.handleMessage(evt)
	}
}

func (c *Client) handleMessage(evt *events.Message) {
	if evt.Info.IsFromMe {
		return
	}
	if evt.Info.Chat.Server == types.GroupServer || evt.Info.Chat.Server == types.NewsletterServer {
		return
	}
	if evt.Info.Chat.Server == "broadcast" || evt.Info.Chat.User == "status" {
		return
	}

	text := messageText(evt)
	ad := extractAdContext(evt)
	if strings.TrimSpace(text) == "" && ad == nil {
		return
	}

	phone := evt.Info.Sender.User
	if phone == "" {
		phone = evt.Info.Chat.User
	}
	if c.onMessage != nil {
		c.onMessage(Inbound{
			Phone:    phone,
			PushName: evt.Info.PushName,
			Text:     text,
			Ad:       ad,
		})
	}
}

func messageText(evt *events.Message) string {
	msg := evt.Message
	if msg == nil {
		return ""
	}
	if t := msg.GetConversation(); t != "" {
		return t
	}
	if ext := msg.GetExtendedTextMessage(); ext != nil {
		return ext.GetText()
	}
	if img := msg.GetImageMessage(); img != nil {
		return img.GetCaption()
	}
	if vid := msg.GetVideoMessage(); vid != nil {
		return vid.GetCaption()
	}
	if doc := msg.GetDocumentMessage(); doc != nil {
		return doc.GetCaption()
	}
	return ""
}

func extractAdContext(evt *events.Message) *AdContext {
	ci := contextInfo(evt.Message)
	if ci == nil {
		return nil
	}
	ad := ci.GetExternalAdReply()
	if ad == nil {
		return nil
	}
	out := &AdContext{
		Title:               ad.GetTitle(),
		Body:                ad.GetBody(),
		SourceType:          ad.GetSourceType(),
		SourceID:            ad.GetSourceID(),
		SourceURL:           ad.GetSourceURL(),
		SourceApp:           ad.GetSourceApp(),
		CtwaClid:            ad.GetCtwaClid(),
		Ref:                 ad.GetRef(),
		GreetingMessageBody: ad.GetGreetingMessageBody(),
		ThumbnailURL:        ad.GetThumbnailURL(),
		MediaURL:            ad.GetMediaURL(),
		ShowAdAttribution:   ad.GetShowAdAttribution(),
		ContainsAutoReply:   ad.GetContainsAutoReply(),
	}
	if out.Title == "" && out.Body == "" && out.SourceID == "" && out.SourceURL == "" && out.CtwaClid == "" && out.GreetingMessageBody == "" {
		return nil
	}
	return out
}

func contextInfo(msg *waE2E.Message) *waE2E.ContextInfo {
	if msg == nil {
		return nil
	}
	if ext := msg.GetExtendedTextMessage(); ext != nil {
		return ext.GetContextInfo()
	}
	if img := msg.GetImageMessage(); img != nil {
		return img.GetContextInfo()
	}
	if vid := msg.GetVideoMessage(); vid != nil {
		return vid.GetContextInfo()
	}
	if doc := msg.GetDocumentMessage(); doc != nil {
		return doc.GetContextInfo()
	}
	if btn := msg.GetButtonsMessage(); btn != nil {
		return btn.GetContextInfo()
	}
	if tmpl := msg.GetTemplateMessage(); tmpl != nil {
		return tmpl.GetContextInfo()
	}
	if ia := msg.GetInteractiveMessage(); ia != nil {
		return ia.GetContextInfo()
	}
	return nil
}
