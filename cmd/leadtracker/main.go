package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/amnasahamed/mhzwa/internal/config"
	"github.com/amnasahamed/mhzwa/internal/extract"
	"github.com/amnasahamed/mhzwa/internal/sheet"
	"github.com/amnasahamed/mhzwa/internal/wa"
	"github.com/joho/godotenv"
)

func main() {
	_ = godotenv.Load()

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	extractor := extract.New(cfg.MinimaxAPIKey, cfg.MinimaxModel, cfg.MinimaxURL)

	store, err := sheet.New(ctx, cfg.GoogleCredentials, cfg.SheetID, cfg.SheetName)
	if err != nil {
		log.Fatalf("sheets: %v", err)
	}

	pipeline := newPipeline(cfg.DebounceWindow, extractor, store)

	client, err := wa.Connect(ctx, cfg.WADBPath, pipeline.Enqueue)
	if err != nil {
		log.Fatalf("whatsapp: %v", err)
	}
	defer client.Disconnect()

	fmt.Println("Lead tracker running. Waiting for inbound DMs...")
	<-ctx.Done()
	fmt.Println("Shutting down...")
	pipeline.Flush(context.Background())
}

type pending struct {
	pushName string
	texts    []string
	ads      []*wa.AdContext
	timer    *time.Timer
}

type pipeline struct {
	window    time.Duration
	extractor *extract.Client
	store     *sheet.Store

	mu   sync.Mutex
	bufs map[string]*pending
}

func newPipeline(window time.Duration, extractor *extract.Client, store *sheet.Store) *pipeline {
	return &pipeline{
		window:    window,
		extractor: extractor,
		store:     store,
		bufs:      map[string]*pending{},
	}
}

func (p *pipeline) Enqueue(msg wa.Inbound) {
	phone := digitsOnly(msg.Phone)
	if phone == "" {
		return
	}
	if strings.TrimSpace(msg.Text) == "" && msg.Ad == nil {
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	buf, ok := p.bufs[phone]
	if !ok {
		buf = &pending{}
		p.bufs[phone] = buf
	}
	if msg.PushName != "" {
		buf.pushName = msg.PushName
	}
	if t := strings.TrimSpace(msg.Text); t != "" {
		buf.texts = append(buf.texts, t)
	}
	if msg.Ad != nil {
		buf.ads = append(buf.ads, msg.Ad)
	}
	if buf.timer != nil {
		buf.timer.Stop()
	}
	phoneCopy := phone
	buf.timer = time.AfterFunc(p.window, func() {
		p.flushPhone(phoneCopy)
	})
}

func (p *pipeline) Flush(ctx context.Context) {
	p.mu.Lock()
	phones := make([]string, 0, len(p.bufs))
	for phone, buf := range p.bufs {
		if buf.timer != nil {
			buf.timer.Stop()
		}
		phones = append(phones, phone)
	}
	p.mu.Unlock()

	for _, phone := range phones {
		p.flushPhoneWithContext(ctx, phone)
	}
}

func (p *pipeline) flushPhone(phone string) {
	p.flushPhoneWithContext(context.Background(), phone)
}

func (p *pipeline) flushPhoneWithContext(ctx context.Context, phone string) {
	p.mu.Lock()
	buf, ok := p.bufs[phone]
	if !ok {
		p.mu.Unlock()
		return
	}
	texts := append([]string(nil), buf.texts...)
	ads := append([]*wa.AdContext(nil), buf.ads...)
	pushName := buf.pushName
	delete(p.bufs, phone)
	p.mu.Unlock()

	if len(texts) == 0 && len(ads) == 0 {
		return
	}

	combined := strings.Join(texts, "\n")
	log.Printf("processing lead %s (%d msgs, %d ad contexts)", phone, len(texts), len(ads))

	in := extract.Input{
		Phone:    phone,
		PushName: pushName,
		Messages: texts,
		Ad:       mergeAdMaps(ads),
	}

	fields, err := p.extractor.Extract(ctx, in)
	colMap := map[string]string{}
	if err != nil {
		log.Printf("extract failed for %s: %v — storing raw only", phone, err)
		if combined != "" {
			colMap["notes"] = combined
		}
		if pushName != "" {
			colMap["whatsapp_name"] = pushName
		}
		seedFromAd(colMap, ads)
	} else {
		colMap = fields.Flatten()
	}

	rawForSheet := combined
	if rawForSheet == "" && len(ads) > 0 {
		rawForSheet = "[ad referral only]"
	}

	if err := p.store.Upsert(ctx, phone, colMap, rawForSheet); err != nil {
		log.Printf("sheet upsert failed for %s: %v", phone, err)
		return
	}
	log.Printf("upserted lead %s", phone)
}

func mergeAdMaps(ads []*wa.AdContext) map[string]any {
	if len(ads) == 0 {
		return nil
	}
	// Prefer the richest / first CTWA context.
	best := ads[0]
	for _, a := range ads[1:] {
		if a == nil {
			continue
		}
		if best == nil || (a.SourceID != "" && best.SourceID == "") || (a.CtwaClid != "" && best.CtwaClid == "") {
			best = a
		}
	}
	if best == nil {
		return nil
	}
	m := map[string]any{}
	put := func(k, v string) {
		if strings.TrimSpace(v) != "" {
			m[k] = v
		}
	}
	put("title", best.Title)
	put("body", best.Body)
	put("source_type", best.SourceType)
	put("source_id", best.SourceID)
	put("source_url", best.SourceURL)
	put("source_app", best.SourceApp)
	put("ctwa_clid", best.CtwaClid)
	put("ref", best.Ref)
	put("greeting_message_body", best.GreetingMessageBody)
	put("thumbnail_url", best.ThumbnailURL)
	put("media_url", best.MediaURL)
	if best.ShowAdAttribution {
		m["show_ad_attribution"] = true
	}
	if best.ContainsAutoReply {
		m["contains_auto_reply"] = true
	}
	if len(m) == 0 {
		return nil
	}
	return m
}

func seedFromAd(colMap map[string]string, ads []*wa.AdContext) {
	m := mergeAdMaps(ads)
	if m == nil {
		return
	}
	if v, ok := m["title"].(string); ok {
		colMap["ad_title"] = v
	}
	if v, ok := m["source_id"].(string); ok {
		colMap["ad_id"] = v
	}
	if v, ok := m["source_url"].(string); ok {
		colMap["instagram_url"] = v
	}
	colMap["source_type"] = "ctwa"
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
