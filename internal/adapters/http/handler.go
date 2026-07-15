package httpadapter

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/rafgod/challengeTNRafael/internal/application/ports/inbound"
	"github.com/rafgod/challengeTNRafael/internal/domain"
	"github.com/rafgod/challengeTNRafael/internal/platform/observability"
)

type Handler struct {
	transactions inbound.TransactionUseCase
	logger       *observability.Logger
	metrics      *observability.Metrics
}

func NewHandler(
	transactions inbound.TransactionUseCase,
	logger *observability.Logger,
	metrics *observability.Metrics,
) *Handler {
	if logger == nil {
		logger = observability.NewLogger("orchestration-api", "dev")
	}
	if metrics == nil {
		metrics = observability.NewMetrics("orchestration-api")
	}
	return &Handler{
		transactions: transactions,
		logger:       logger,
		metrics:      metrics,
	}
}

func (h *Handler) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", h.health)
	mux.HandleFunc("POST /transactions", h.createTransaction)
	mux.HandleFunc("GET /transactions", h.listTransactions)
	mux.HandleFunc("GET /transactions/{id}", h.getTransaction)
	mux.HandleFunc("GET /receivables", h.listReceivables)
	mux.HandleFunc("GET /receivables/{id}", h.getReceivable)
	return h.withObservability(mux)
}

func (h *Handler) withObservability(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		corr := r.Header.Get("X-Correlation-ID")
		if corr == "" {
			corr = newCorrelationID()
		}
		ctx := observability.WithCorrelationID(r.Context(), corr)
		r = r.WithContext(ctx)
		w.Header().Set("X-Correlation-ID", corr)

		rw := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)

		method := r.Method + " " + r.URL.Path
		duration := int(time.Since(start).Milliseconds())
		h.metrics.ObserveLatency(method, duration)
		status := http.StatusText(rw.status)
		if rw.status >= 400 {
			h.metrics.IncError(method)
			h.logger.ErrorFinish(ctx, method, duration, status, errors.New(http.StatusText(rw.status)), "")
			return
		}
		h.logger.InfoFinish(ctx, method, duration, status)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func newCorrelationID() string {
	buf := make([]byte, 8)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func (h *Handler) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type createTransactionRequest struct {
	Value              string `json:"value"`
	Description        string `json:"description"`
	Method             string `json:"method"`
	CardNumber         string `json:"cardNumber"`
	CardHolderName     string `json:"cardHolderName"`
	CardExpirationDate string `json:"cardExpirationDate"`
	CardCvv            string `json:"cardCvv"`
}

type transactionResponse struct {
	ID                 string `json:"id"`
	Value              string `json:"value"`
	Description        string `json:"description"`
	Method             string `json:"method"`
	CardNumber         string `json:"cardNumber"`
	CardHolderName     string `json:"cardHolderName"`
	CardExpirationDate string `json:"cardExpirationDate"`
	CardCvv            string `json:"cardCvv"`
}

type receivableResponse struct {
	ID            string `json:"id"`
	TransactionID string `json:"transaction_id"`
	Status        string `json:"status"`
	CreateDate    string `json:"create_date"`
	Subtotal      string `json:"subtotal"`
	Discount      string `json:"discount"`
	Total         string `json:"total"`
}

type createTransactionResponse struct {
	Transaction transactionResponse `json:"transaction"`
	Receivable  receivableResponse  `json:"receivable"`
}

func (h *Handler) createTransaction(w http.ResponseWriter, r *http.Request) {
	if h.transactions == nil {
		writeError(w, http.StatusInternalServerError, "transactions not configured")
		return
	}

	var req createTransactionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}

	result, err := h.transactions.Create(r.Context(), inbound.CreateTransactionCommand{
		Value:              req.Value,
		Description:        req.Description,
		Method:             req.Method,
		CardNumber:         req.CardNumber,
		CardHolderName:     req.CardHolderName,
		CardExpirationDate: req.CardExpirationDate,
		CardCvv:            req.CardCvv,
	})
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidAmount),
			errors.Is(err, domain.ErrInvalidPaymentMethod),
			errors.Is(err, domain.ErrInvalidCard),
			errors.Is(err, domain.ErrInvalidExpiration):
			writeError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, domain.ErrIDGenerationFailed),
			errors.Is(err, domain.ErrIDGenerationTimeout),
			errors.Is(err, domain.ErrIDLockNotAcquired):
			writeError(w, http.StatusServiceUnavailable, "id generation unavailable")
		case errors.Is(err, domain.ErrOrchestrationFailed):
			writeError(w, http.StatusBadGateway, "orchestration failed")
		default:
			writeError(w, http.StatusInternalServerError, "orchestration failed")
		}
		return
	}

	writeJSON(w, http.StatusCreated, createTransactionResponse{
		Transaction: toTransactionResponse(result.Transaction),
		Receivable:  toReceivableResponse(result.Receivable),
	})
}

func (h *Handler) listTransactions(w http.ResponseWriter, r *http.Request) {
	if h.transactions == nil {
		writeError(w, http.StatusInternalServerError, "transactions not configured")
		return
	}
	list, err := h.transactions.List(r.Context())
	if err != nil {
		h.writeQueryError(w, err)
		return
	}
	out := make([]transactionResponse, 0, len(list))
	for _, tx := range list {
		out = append(out, toTransactionResponse(tx))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) getTransaction(w http.ResponseWriter, r *http.Request) {
	if h.transactions == nil {
		writeError(w, http.StatusInternalServerError, "transactions not configured")
		return
	}
	tx, err := h.transactions.GetByID(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeQueryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toTransactionResponse(tx))
}

func (h *Handler) listReceivables(w http.ResponseWriter, r *http.Request) {
	if h.transactions == nil {
		writeError(w, http.StatusInternalServerError, "transactions not configured")
		return
	}
	list, err := h.transactions.ListReceivables(r.Context())
	if err != nil {
		h.writeQueryError(w, err)
		return
	}
	out := make([]receivableResponse, 0, len(list))
	for _, rec := range list {
		out = append(out, toReceivableResponse(rec))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) getReceivable(w http.ResponseWriter, r *http.Request) {
	if h.transactions == nil {
		writeError(w, http.StatusInternalServerError, "transactions not configured")
		return
	}
	rec, err := h.transactions.GetReceivableByID(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeQueryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toReceivableResponse(rec))
}

func (h *Handler) writeQueryError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrTransactionNotFound):
		writeError(w, http.StatusNotFound, domain.ErrTransactionNotFound.Error())
	case errors.Is(err, domain.ErrReceivableNotFound):
		writeError(w, http.StatusNotFound, domain.ErrReceivableNotFound.Error())
	case errors.Is(err, domain.ErrPersistenceUnavailable):
		writeError(w, http.StatusBadGateway, "persistence unavailable")
	default:
		writeError(w, http.StatusBadGateway, "persistence unavailable")
	}
}

func toTransactionResponse(tx *domain.Transaction) transactionResponse {
	return transactionResponse{
		ID:                 tx.ID(),
		Value:              tx.Value(),
		Description:        tx.Description(),
		Method:             tx.Method(),
		CardNumber:         tx.CardNumber(),
		CardHolderName:     tx.CardHolderName(),
		CardExpirationDate: tx.CardExpirationDate(),
		CardCvv:            tx.CardCvv(),
	}
}

func toReceivableResponse(rec *domain.Receivable) receivableResponse {
	return receivableResponse{
		ID:            rec.ID(),
		TransactionID: rec.TransactionID(),
		Status:        rec.Status(),
		CreateDate:    rec.CreateDate(),
		Subtotal:      rec.Subtotal(),
		Discount:      rec.Discount(),
		Total:         rec.Total(),
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
