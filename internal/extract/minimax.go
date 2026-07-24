package extract

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
)

const systemPrompt = `You are a lead intake clerk for WhatsApp DMs (often from Instagram / Meta ads).
Read ALL provided context (lead messages, WhatsApp profile name, ad/referral metadata, shared links) and arrange it into one clean JSON object for a spreadsheet row.

Return ONLY a single JSON object. No markdown. No explanation.

Schema:
{
  "name": string,
  "university": string,
  "referred_by": string,
  "notes": string,
  "source_type": string,
  "ad_set": string,
  "ad_title": string,
  "ad_id": string,
  "instagram_post_id": string,
  "instagram_url": string,
  "interest": string,
  "product": string,
  "country": string,
  "language": string,
  "whatsapp_name": string,
  "extra": { "<snake_case_key>": "<string value>" }
}

Field guidance:
- name: person's real name if stated; else empty (do not invent). whatsapp_name is separate (profile/push name).
- university / referred_by: only if clearly present.
- source_type: one of "ctwa" (Click-to-WhatsApp / Instagram ad automated greeting), "instagram_post" (shared instagram.com/p/... link), "organic", or "unknown".
- ad_title: ad headline or shared post caption summary (short).
- ad_id: Meta source id from referral metadata when present.
- ad_set: best human label for which ad/creative this is — use ad title, product (e.g. NeatCV, dissertation help), language/market, price if mentioned. Example: "NeatCV Malayalam CV ₹199" or "Dissertation help IG CTWA". If unsure, still invent a short descriptive label from the creative text, not "unknown".
- instagram_url / instagram_post_id: extract from any instagram.com/p/<id>/ or /reel/<id>/ links.
- interest / product: what they want (CV writing, dissertation, etc.) inferred from ad + message.
- country: infer from phone country code hint if given, or message context (e.g. +91 → India, +94 → Sri Lanka).
- language: primary language of the lead/ad (english, malayalam, etc.).
- notes: short leftovers that do not fit other fields.
- extra: any other useful facts as snake_case keys (course, budget, city, deadline, ...). Do not duplicate top-level keys.
- Never put the lead's phone into extra (already stored separately).
- Empty string for unknown top-level fields; omit empty keys from extra.
- Prefer arranging over dumping raw blobs into notes.`

type Client struct {
	apiKey string
	model  string
	url    string
	http   *http.Client
}

// Input is everything the model should see for one lead batch.
type Input struct {
	Phone    string         `json:"phone"`
	PushName string         `json:"whatsapp_push_name,omitempty"`
	Messages []string       `json:"messages"`
	Ad       map[string]any `json:"ad_referral,omitempty"`
}

type Fields struct {
	Name             string            `json:"name"`
	University       string            `json:"university"`
	ReferredBy       string            `json:"referred_by"`
	Notes            string            `json:"notes"`
	SourceType       string            `json:"source_type"`
	AdSet            string            `json:"ad_set"`
	AdTitle          string            `json:"ad_title"`
	AdID             string            `json:"ad_id"`
	InstagramPostID  string            `json:"instagram_post_id"`
	InstagramURL     string            `json:"instagram_url"`
	Interest         string            `json:"interest"`
	Product          string            `json:"product"`
	Country          string            `json:"country"`
	Language         string            `json:"language"`
	WhatsAppName     string            `json:"whatsapp_name"`
	Extra            map[string]string `json:"extra"`
}

func New(apiKey, model, url string) *Client {
	return &Client{
		apiKey: apiKey,
		model:  model,
		url:    url,
		http:   &http.Client{Timeout: 60 * time.Second},
	}
}

func (c *Client) Extract(ctx context.Context, in Input) (Fields, error) {
	userPayload, err := json.MarshalIndent(in, "", "  ")
	if err != nil {
		return Fields{}, err
	}

	payload := map[string]any{
		"model": c.model,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": "Arrange this WhatsApp lead into the JSON schema:\n\n" + string(userPayload)},
		},
		"temperature": 0.1,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return Fields{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return Fields{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return Fields{}, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return Fields{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Fields{}, fmt.Errorf("minimax HTTP %d: %s", resp.StatusCode, truncate(string(raw), 400))
	}

	var envelope struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return Fields{}, fmt.Errorf("decode minimax response: %w", err)
	}
	if len(envelope.Choices) == 0 {
		return Fields{}, fmt.Errorf("minimax returned no choices")
	}

	content := strings.TrimSpace(envelope.Choices[0].Message.Content)
	content = stripCodeFence(content)

	var fields Fields
	if err := json.Unmarshal([]byte(content), &fields); err != nil {
		return Fields{}, fmt.Errorf("parse extract JSON: %w (content=%q)", err, truncate(content, 200))
	}
	if fields.Extra == nil {
		fields.Extra = map[string]string{}
	}
	return fields, nil
}

// Flatten maps known + extra fields into a sheet column map (normalized keys).
func (f Fields) Flatten() map[string]string {
	out := map[string]string{}
	set := func(k, v string) {
		k = NormalizeKey(k)
		v = strings.TrimSpace(v)
		if k == "" || v == "" {
			return
		}
		out[k] = v
	}
	set("name", f.Name)
	set("university", f.University)
	set("referred_by", f.ReferredBy)
	set("notes", f.Notes)
	set("source_type", f.SourceType)
	set("ad_set", f.AdSet)
	set("ad_title", f.AdTitle)
	set("ad_id", f.AdID)
	set("instagram_post_id", f.InstagramPostID)
	set("instagram_url", f.InstagramURL)
	set("interest", f.Interest)
	set("product", f.Product)
	set("country", f.Country)
	set("language", f.Language)
	set("whatsapp_name", f.WhatsAppName)
	for k, v := range f.Extra {
		set(k, v)
	}
	return out
}

func NormalizeKey(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	var b strings.Builder
	prevUnderscore := false
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			prevUnderscore = false
		case r == '_' || r == ' ' || r == '-' || r == '/' || r == '.':
			if b.Len() > 0 && !prevUnderscore {
				b.WriteByte('_')
				prevUnderscore = true
			}
		}
	}
	return strings.Trim(b.String(), "_")
}

func stripCodeFence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	s = strings.TrimPrefix(s, "```")
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, "```")
	return strings.TrimSpace(s)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
