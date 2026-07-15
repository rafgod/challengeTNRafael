package jsonserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rafgod/challengeTNRafael/internal/domain"
	"github.com/rafgod/challengeTNRafael/internal/platform/observability"
)

const correlationHeader = "X-Correlation-ID"

var errNotFound = errors.New("resource not found")

type Client struct {
	baseURL    string
	httpClient *http.Client
	writeMu    sync.Mutex // serializa escrituras para evitar lost-updates por --watch de json-server
}

func NewClient(baseURL string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout: 15 * time.Second,
			Transport: &http.Transport{
				DisableKeepAlives: true,
			},
		}
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}
	return &Client{baseURL: baseURL, httpClient: httpClient}
}

type transactionDTO struct {
	ID                 string `json:"id"`
	Value              string `json:"value"`
	Description        string `json:"description"`
	Method             string `json:"method"`
	CardNumber         string `json:"cardNumber"`
	CardHolderName     string `json:"cardHolderName"`
	CardExpirationDate string `json:"cardExpirationDate"`
	CardCvv            string `json:"cardCvv"`
}

type receivableDTO struct {
	ID            string `json:"id"`
	TransactionID string `json:"transaction_id"`
	Status        string `json:"status"`
	CreateDate    string `json:"create_date"`
	Subtotal      string `json:"subtotal"`
	Discount      string `json:"discount"`
	Total         string `json:"total"`
}

func (c *Client) SaveTransaction(ctx context.Context, tx *domain.Transaction) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	dto := transactionDTO{
		ID:                 tx.ID(),
		Value:              tx.Value(),
		Description:        tx.Description(),
		Method:             tx.Method(),
		CardNumber:         tx.CardNumber(),
		CardHolderName:     tx.CardHolderName(),
		CardExpirationDate: tx.CardExpirationDate(),
		CardCvv:            tx.CardCvv(),
	}
	if err := c.postJSON(ctx, "/transactions", dto); err != nil {
		return err
	}
	return c.ensureTransactionPersisted(ctx, tx.ID())
}

func (c *Client) DeleteTransaction(ctx context.Context, id string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.baseURL+"/transactions/"+id, nil)
	if err != nil {
		return err
	}
	c.propagate(ctx, req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("delete transaction status %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

func (c *Client) FindTransactionByID(ctx context.Context, id string) (*domain.Transaction, error) {
	var dto transactionDTO
	if err := c.getJSON(ctx, "/transactions/"+id, &dto); err != nil {
		return nil, err
	}
	return domain.RestoreTransaction(
		dto.ID, dto.Value, dto.Description, dto.Method,
		dto.CardNumber, dto.CardHolderName, dto.CardExpirationDate, dto.CardCvv,
	), nil
}

func (c *Client) FindAllTransactions(ctx context.Context) ([]*domain.Transaction, error) {
	var list []transactionDTO
	if err := c.getJSON(ctx, "/transactions", &list); err != nil {
		return nil, err
	}
	out := make([]*domain.Transaction, 0, len(list))
	for _, dto := range list {
		out = append(out, domain.RestoreTransaction(
			dto.ID, dto.Value, dto.Description, dto.Method,
			dto.CardNumber, dto.CardHolderName, dto.CardExpirationDate, dto.CardCvv,
		))
	}
	return out, nil
}

func (c *Client) SaveReceivable(ctx context.Context, r *domain.Receivable) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	dto := receivableDTO{
		ID:            r.ID(),
		TransactionID: r.TransactionID(),
		Status:        r.Status(),
		CreateDate:    r.CreateDate(),
		Subtotal:      r.Subtotal(),
		Discount:      r.Discount(),
		Total:         r.Total(),
	}
	if err := c.postJSON(ctx, "/receivables", dto); err != nil {
		return err
	}
	return c.ensureReceivablePersisted(ctx, r.ID())
}

func (c *Client) FindReceivableByID(ctx context.Context, id string) (*domain.Receivable, error) {
	var dto receivableDTO
	if err := c.getJSON(ctx, "/receivables/"+id, &dto); err != nil {
		return nil, err
	}
	return domain.RestoreReceivable(
		dto.ID, dto.TransactionID, dto.Status, dto.CreateDate,
		dto.Subtotal, dto.Discount, dto.Total,
	), nil
}

func (c *Client) FindAllReceivables(ctx context.Context) ([]*domain.Receivable, error) {
	var list []receivableDTO
	if err := c.getJSON(ctx, "/receivables", &list); err != nil {
		return nil, err
	}
	out := make([]*domain.Receivable, 0, len(list))
	for _, dto := range list {
		out = append(out, domain.RestoreReceivable(
			dto.ID, dto.TransactionID, dto.Status, dto.CreateDate,
			dto.Subtotal, dto.Discount, dto.Total,
		))
	}
	return out, nil
}

func (c *Client) ensureTransactionPersisted(ctx context.Context, id string) error {
	if _, err := c.FindTransactionByID(ctx, id); err != nil {
		return fmt.Errorf("transaction %s not persisted after POST: %w", id, err)
	}
	return nil
}

func (c *Client) ensureReceivablePersisted(ctx context.Context, id string) error {
	if _, err := c.FindReceivableByID(ctx, id); err != nil {
		return fmt.Errorf("receivable %s not persisted after POST: %w", id, err)
	}
	return nil
}

func (c *Client) postJSON(ctx context.Context, path string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c.propagate(ctx, req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer drainAndClose(resp.Body)

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("POST %s status %d: %s", path, resp.StatusCode, string(respBody))
	}
	return nil
}

func (c *Client) getJSON(ctx context.Context, path string, dest any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	c.propagate(ctx, req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer drainAndClose(resp.Body)

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusNotFound {
		return errNotFound
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("GET %s status %d: %s", path, resp.StatusCode, string(respBody))
	}
	return json.Unmarshal(respBody, dest)
}

func (c *Client) propagate(ctx context.Context, req *http.Request) {
	if id := observability.CorrelationID(ctx); id != "" {
		req.Header.Set(correlationHeader, id)
	}
}

func drainAndClose(body io.ReadCloser) {
	if body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, body)
	_ = body.Close()
}
