// Package llm calls OpenRouter's vision API to extract structured receipt data.
package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const endpoint = "https://openrouter.ai/api/v1/chat/completions"

// The instruction is kept strict and stable; it mirrors the manually validated prompt.
const extractPrompt = `You are extracting data from a German supermarket/drugstore receipt image.
Return ONLY a JSON object, no prose, no markdown fences, with this exact shape:
{
  "store": string,
  "date": string,        // as printed, prefer DD.MM.YYYY
  "time": string,        // time of purchase as printed if present, e.g. "18:10:42", else ""
  "receipt_no": string,  // the receipt number printed on the receipt (REWE: "Beleg-Nr."), digits only if possible, else ""
  "trace_no": string,    // the trace number if printed (REWE: "Trace-Nr."), else ""
  "total": string,       // the SUMME / total, as printed e.g. "45,53"
  "items": [
    {
      "name": string,            // item name as printed
      "quantity": string,        // number of units, "1" if not stated; use the "N Stk" count if present
      "unit_price": string,      // price per single unit as printed, e.g. "2,39"
      "line_total": string,      // total for this line as printed, e.g. "4,78"
      "tax_class": string        // the trailing A/B marker if present, else ""
    }
  ]
}
Numbers must be copied exactly as printed (German format with comma decimals). Do not compute or round.
Exclude non-item lines like deposit totals, payment lines, tax summaries.`

type Client struct {
	apiKey string
	model  string
	http   *http.Client
}

func New(apiKey, model string) *Client {
	return &Client{apiKey: apiKey, model: model, http: &http.Client{Timeout: 120 * time.Second}}
}

// RawItem/RawReceipt mirror the model's JSON output (all strings, unparsed).
type RawItem struct {
	Name      string `json:"name"`
	Quantity  string `json:"quantity"`
	UnitPrice string `json:"unit_price"`
	LineTotal string `json:"line_total"`
	TaxClass  string `json:"tax_class"`
}

type RawReceipt struct {
	Store     string    `json:"store"`
	Date      string    `json:"date"`
	Time      string    `json:"time"`
	ReceiptNo string    `json:"receipt_no"`
	TraceNo   string    `json:"trace_no"`
	Total     string    `json:"total"`
	Items     []RawItem `json:"items"`
}

// Result bundles the parsed extraction with the raw response and usage for the trace.
type Result struct {
	Receipt          RawReceipt
	RawResponse      json.RawMessage // the full OpenRouter response JSON
	Model            string
	PromptTokens     int
	CompletionTokens int
	CostUSD          float64
}

type orResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int     `json:"prompt_tokens"`
		CompletionTokens int     `json:"completion_tokens"`
		Cost             float64 `json:"cost"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// ExtractImage sends an image file to the model and returns the parsed result.
func (c *Client) ExtractImage(ctx context.Context, imagePath string) (*Result, error) {
	data, err := os.ReadFile(imagePath)
	if err != nil {
		return nil, fmt.Errorf("read image: %w", err)
	}
	mime := mimeFor(imagePath)
	dataURI := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)

	reqBody := map[string]any{
		"model": c.model,
		"messages": []any{
			map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "text", "text": extractPrompt},
					map[string]any{"type": "image_url", "image_url": map[string]any{"url": dataURI}},
				},
			},
		},
	}
	buf, _ := json.Marshal(reqBody)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("openrouter request: %w", err)
	}
	defer resp.Body.Close()

	var raw bytes.Buffer
	if _, err := raw.ReadFrom(resp.Body); err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("openrouter status %d: %s", resp.StatusCode, raw.String())
	}

	var or orResponse
	if err := json.Unmarshal(raw.Bytes(), &or); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	if or.Error != nil {
		return nil, fmt.Errorf("openrouter error: %s", or.Error.Message)
	}
	if len(or.Choices) == 0 {
		return nil, fmt.Errorf("no choices in response")
	}

	content := stripFences(or.Choices[0].Message.Content)
	var rr RawReceipt
	if err := json.Unmarshal([]byte(content), &rr); err != nil {
		return nil, fmt.Errorf("parse model JSON: %w\ncontent: %s", err, content)
	}

	return &Result{
		Receipt:          rr,
		RawResponse:      json.RawMessage(raw.Bytes()),
		Model:            c.model,
		PromptTokens:     or.Usage.PromptTokens,
		CompletionTokens: or.Usage.CompletionTokens,
		CostUSD:          or.Usage.Cost,
	}, nil
}

// stripFences removes ```json ... ``` markdown fences the model may wrap output in.
func stripFences(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	}
	return strings.TrimSpace(s)
}

func mimeFor(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".heic":
		return "image/heic"
	default:
		return "image/jpeg"
	}
}
