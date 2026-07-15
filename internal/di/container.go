package di

import (
	"os"

	httpadapter "github.com/rafgod/challengeTNRafael/internal/adapters/http"
	"github.com/rafgod/challengeTNRafael/internal/adapters/numerator"
	"github.com/rafgod/challengeTNRafael/internal/adapters/persistence/jsonserver"
	"github.com/rafgod/challengeTNRafael/internal/application/ports/inbound"
	"github.com/rafgod/challengeTNRafael/internal/application/ports/outbound"
	"github.com/rafgod/challengeTNRafael/internal/application/usecase"
	"github.com/rafgod/challengeTNRafael/internal/platform/observability"
)

type Container struct {
	TransactionUseCase inbound.TransactionUseCase
	Handler            *httpadapter.Handler
	IDGenerator        outbound.IDGenerator
	IDStrategy         string
	Logger             *observability.Logger
	Metrics            *observability.Metrics
}

func New() *Container {
	env := os.Getenv("APP_ENV")
	if env == "" {
		env = "dev"
	}
	logger := observability.NewLogger("orchestration-api", env)
	metrics := observability.NewMetrics("orchestration-api")

	numeratorURL := os.Getenv("NUMERATOR_URL")
	if numeratorURL == "" {
		numeratorURL = "http://localhost:3000"
	}
	jsonServerURL := os.Getenv("JSON_SERVER_URL")
	if jsonServerURL == "" {
		jsonServerURL = "http://localhost:8080"
	}

	numeratorClient := numerator.NewClient(
		numerator.WithBaseURL(numeratorURL),
		numerator.WithLogger(logger),
		numerator.WithMetrics(metrics),
	)
	strategy := numerator.StrategyFromEnv()
	idGen := numerator.NewStrategyGenerator(numeratorClient, strategy)

	jsClient := jsonserver.NewClient(jsonServerURL, nil)
	txRepo := jsonserver.NewTransactionRepository(jsClient)
	rxRepo := jsonserver.NewReceivableRepository(jsClient)

	transactions := usecase.NewTransactionService(idGen, txRepo, rxRepo)
	handler := httpadapter.NewHandler(transactions, logger, metrics)

	return &Container{
		TransactionUseCase: transactions,
		Handler:            handler,
		IDGenerator:        idGen,
		IDStrategy:         strategy,
		Logger:             logger,
		Metrics:            metrics,
	}
}
