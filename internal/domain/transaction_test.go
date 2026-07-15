package domain_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rafgod/challengeTNRafael/internal/domain"
)

func TestMaskCardNumber(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "1111", domain.MaskCardNumber("4111111111111111"))
}

func TestBuildReceivableCreditAnyValue(t *testing.T) {
	t.Parallel()
	tx, err := domain.NewTransaction("1", "250.00", "x", domain.MethodCreditCard, "4111111111111111", "A", "04/28", "123")
	require.NoError(t, err)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rx, err := domain.BuildReceivable("2", tx, now)
	require.NoError(t, err)
	assert.Equal(t, domain.ReceivableWaitingFunds, rx.Status())
	assert.Equal(t, "10.00", rx.Discount())
	assert.Equal(t, "240.00", rx.Total())
	assert.Equal(t, now.AddDate(0, 0, 30).Format(time.RFC3339), rx.CreateDate())
}

func TestBuildReceivableDebit(t *testing.T) {
	t.Parallel()
	tx, err := domain.NewTransaction("1", "100.00", "x", domain.MethodDebitCard, "4111111111111111", "A", "04/28", "123")
	require.NoError(t, err)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rx, err := domain.BuildReceivable("2", tx, now)
	require.NoError(t, err)
	assert.Equal(t, domain.ReceivablePaid, rx.Status())
	assert.Equal(t, "2.00", rx.Discount())
	assert.Equal(t, "98.00", rx.Total())
}

func TestInvalidAmount(t *testing.T) {
	t.Parallel()
	_, err := domain.NewTransaction("1", "0", "x", domain.MethodDebitCard, "4111", "A", "04/28", "123")
	assert.ErrorIs(t, err, domain.ErrInvalidAmount)
}
