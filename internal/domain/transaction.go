package domain

import (
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/shopspring/decimal"
)

var (
	ErrInvalidAmount        = errors.New("invalid amount")
	ErrInvalidPaymentMethod = errors.New("invalid payment method")
	ErrInvalidCard          = errors.New("invalid card data")
	ErrInvalidExpiration    = errors.New("invalid card expiration")
	ErrOrchestrationFailed  = errors.New("orchestration failed")
	ErrTransactionNotFound  = errors.New("transaction not found")
	ErrReceivableNotFound   = errors.New("receivable not found")
	ErrPersistenceUnavailable = errors.New("persistence unavailable")
)

const (
	MethodDebitCard  = "debit_card"
	MethodCreditCard = "credit_card"

	ReceivablePaid         = "paid"
	ReceivableWaitingFunds = "waiting_funds"
)

var expirationRE = regexp.MustCompile(`^(0[1-9]|1[0-2])\/\d{2}$`)

type Transaction struct {
	id                 string
	value              string
	description        string
	method             string
	cardNumber         string
	cardHolderName     string
	cardExpirationDate string
	cardCvv            string
}

func NewTransaction(
	id, value, description, method, cardNumber, holder, expiration, cvv string,
) (*Transaction, error) {
	amount, err := parsePositiveAmount(value)
	if err != nil {
		return nil, err
	}
	if method != MethodDebitCard && method != MethodCreditCard {
		return nil, ErrInvalidPaymentMethod
	}
	if strings.TrimSpace(cardNumber) == "" || strings.TrimSpace(holder) == "" || strings.TrimSpace(cvv) == "" {
		return nil, ErrInvalidCard
	}
	if !expirationRE.MatchString(expiration) {
		return nil, ErrInvalidExpiration
	}
	masked := MaskCardNumber(cardNumber)
	if len(masked) == 0 {
		return nil, ErrInvalidCard
	}

	return &Transaction{
		id:                 id,
		value:              amount.StringFixed(2),
		description:        description,
		method:             method,
		cardNumber:         masked,
		cardHolderName:     holder,
		cardExpirationDate: expiration,
		cardCvv:            cvv,
	}, nil
}

func (t *Transaction) ID() string                 { return t.id }
func (t *Transaction) Value() string              { return t.value }
func (t *Transaction) Description() string        { return t.description }
func (t *Transaction) Method() string             { return t.method }
func (t *Transaction) CardNumber() string         { return t.cardNumber }
func (t *Transaction) CardHolderName() string     { return t.cardHolderName }
func (t *Transaction) CardExpirationDate() string { return t.cardExpirationDate }
func (t *Transaction) CardCvv() string            { return t.cardCvv }

type Receivable struct {
	id            string
	transactionID string
	status        string
	createDate    string
	subtotal      string
	discount      string
	total         string
}

func BuildReceivable(id string, tx *Transaction, now time.Time) (*Receivable, error) {
	value, err := decimal.NewFromString(tx.Value())
	if err != nil {
		return nil, ErrInvalidAmount
	}

	var (
		feePercent decimal.Decimal
		status     string
		createDate time.Time
	)
	switch tx.Method() {
	case MethodDebitCard:
		feePercent = decimal.NewFromFloat(0.02)
		status = ReceivablePaid
		createDate = now
	case MethodCreditCard:
		feePercent = decimal.NewFromFloat(0.04)
		status = ReceivableWaitingFunds
		createDate = now.AddDate(0, 0, 30)
	default:
		return nil, ErrInvalidPaymentMethod
	}

	discount := value.Mul(feePercent).Round(2)
	total := value.Sub(discount).Round(2)

	return &Receivable{
		id:            id,
		transactionID: tx.ID(),
		status:        status,
		createDate:    createDate.Format(time.RFC3339),
		subtotal:      value.StringFixed(2),
		discount:      discount.StringFixed(2),
		total:         total.StringFixed(2),
	}, nil
}

func (r *Receivable) ID() string            { return r.id }
func (r *Receivable) TransactionID() string { return r.transactionID }
func (r *Receivable) Status() string        { return r.status }
func (r *Receivable) CreateDate() string    { return r.createDate }
func (r *Receivable) Subtotal() string      { return r.subtotal }
func (r *Receivable) Discount() string      { return r.discount }
func (r *Receivable) Total() string         { return r.total }

func RestoreReceivable(id, transactionID, status, createDate, subtotal, discount, total string) *Receivable {
	return &Receivable{
		id:            id,
		transactionID: transactionID,
		status:        status,
		createDate:    createDate,
		subtotal:      subtotal,
		discount:      discount,
		total:         total,
	}
}

func RestoreTransaction(id, value, description, method, cardNumber, holder, expiration, cvv string) *Transaction {
	return &Transaction{
		id:                 id,
		value:              value,
		description:        description,
		method:             method,
		cardNumber:         cardNumber,
		cardHolderName:     holder,
		cardExpirationDate: expiration,
		cardCvv:            cvv,
	}
}

func MaskCardNumber(card string) string {
	digits := make([]rune, 0, len(card))
	for _, r := range card {
		if unicode.IsDigit(r) {
			digits = append(digits, r)
		}
	}
	if len(digits) < 4 {
		return string(digits)
	}
	return string(digits[len(digits)-4:])
}

func ValidateTransactionInput(value, method, cardNumber, holder, expiration, cvv string) error {
	_, err := NewTransaction("tmp", value, "", method, cardNumber, holder, expiration, cvv)
	return err
}

func parsePositiveAmount(value string) (decimal.Decimal, error) {
	amount, err := decimal.NewFromString(strings.TrimSpace(value))
	if err != nil || !amount.IsPositive() {
		return decimal.Zero, ErrInvalidAmount
	}
	return amount, nil
}
