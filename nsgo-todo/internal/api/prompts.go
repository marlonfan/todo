package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type Prompt struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id"`
	Title     string    `json:"title"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type PromptAskHistory struct {
	ID            int64     `json:"id"`
	UserID        int64     `json:"user_id"`
	PromptID      *int64    `json:"prompt_id,omitempty"`
	PromptTitle   string    `json:"prompt_title"`
	PromptContent string    `json:"prompt_content,omitempty"`
	Input         string    `json:"input"`
	Reasoning     string    `json:"reasoning,omitempty"`
	Output        string    `json:"output"`
	Status        string    `json:"status"`
	FinishReason  string    `json:"finish_reason,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type PromptAskHistoryPage struct {
	Items      []PromptAskHistory `json:"items"`
	NextCursor int64              `json:"next_cursor"`
	HasMore    bool               `json:"has_more"`
}

func (c *Client) Prompts(ctx context.Context) ([]Prompt, error) {
	var out []Prompt
	err := c.Do(ctx, http.MethodGet, "/prompts", nil, &out, 0)
	return out, err
}

func (c *Client) CreatePrompt(ctx context.Context, title, content string) (Prompt, error) {
	var out Prompt
	err := c.Do(ctx, http.MethodPost, "/prompts", map[string]string{
		"title":   title,
		"content": content,
	}, &out, 0)
	return out, err
}

func (c *Client) UpdatePrompt(ctx context.Context, id int64, title, content string) (Prompt, error) {
	var out Prompt
	err := c.Do(ctx, http.MethodPut, fmt.Sprintf("/prompts/%d", id), map[string]string{
		"title":   title,
		"content": content,
	}, &out, 0)
	return out, err
}

func (c *Client) DeletePrompt(ctx context.Context, id int64) error {
	return c.Do(ctx, http.MethodDelete, fmt.Sprintf("/prompts/%d", id), nil, nil, 0)
}

func (c *Client) PromptAskHistory(ctx context.Context, limit int) (PromptAskHistoryPage, error) {
	if limit <= 0 {
		limit = 50
	}
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	var out PromptAskHistoryPage
	err := c.Do(ctx, http.MethodGet, "/prompts/history?"+q.Encode(), nil, &out, 0)
	return out, err
}

func (c *Client) CreatePromptAskHistory(ctx context.Context, promptID int64, input, output string) (PromptAskHistory, error) {
	var out PromptAskHistory
	err := c.Do(ctx, http.MethodPost, "/prompts/history", map[string]any{
		"prompt_id": promptID,
		"input":     input,
		"output":    output,
		"status":    "completed",
	}, &out, 0)
	return out, err
}

func (c *Client) DeletePromptAskHistory(ctx context.Context, id int64) error {
	return c.Do(ctx, http.MethodDelete, fmt.Sprintf("/prompts/history/%d", id), nil, nil, 0)
}
