package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

type createResponse struct {
	Transaction struct {
		ID     string `json:"id"`
		Method string `json:"method"`
	} `json:"transaction"`
	Receivable struct {
		ID            string `json:"id"`
		TransactionID string `json:"transaction_id"`
	} `json:"receivable"`
}

func main() {
	baseURL := flag.String("url", "http://localhost:8090", "orchestration API base URL")
	n := flag.Int("n", 1000, "total requests (half debit_card, half credit_card)")
	concurrency := flag.Int("c", 50, "concurrent workers")
	flag.Parse()

	var (
		okCount   atomic.Int64
		failCount atomic.Int64
		okDebit   atomic.Int64
		okCredit  atomic.Int64
		dupTx     atomic.Int64
		dupRx     atomic.Int64
		orphanRx  atomic.Int64
		txIDs     sync.Map
		rxIDs     sync.Map
		statuses  sync.Map
	)

	client := &http.Client{
		Timeout: 60 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        *concurrency,
			MaxIdleConnsPerHost: *concurrency,
		},
	}

	jobs := make(chan string, *n)
	var wg sync.WaitGroup
	start := time.Now()

	for i := 0; i < *concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for method := range jobs {
				payload := payloadFor(method)
				code, cre, err := postTransaction(client, *baseURL, payload)
				incrStatus(&statuses, code)
				if err != nil || code != http.StatusCreated || cre == nil {
					failCount.Add(1)
					continue
				}
				okCount.Add(1)
				if cre.Transaction.Method == "debit_card" {
					okDebit.Add(1)
				} else {
					okCredit.Add(1)
				}
				if _, loaded := txIDs.LoadOrStore(cre.Transaction.ID, true); loaded {
					dupTx.Add(1)
				}
				if _, loaded := rxIDs.LoadOrStore(cre.Receivable.ID, true); loaded {
					dupRx.Add(1)
				}
				if cre.Receivable.TransactionID != cre.Transaction.ID {
					orphanRx.Add(1)
				}
			}
		}()
	}

	// Mitad debit_card, mitad credit_card (si n es impar, credit_card lleva uno más).
	for i := 0; i < *n; i++ {
		if i%2 == 0 {
			jobs <- "debit_card"
		} else {
			jobs <- "credit_card"
		}
	}
	close(jobs)
	wg.Wait()
	elapsed := time.Since(start)

	fmt.Println("=== Load test result ===")
	fmt.Printf("url:          %s\n", *baseURL)
	fmt.Printf("requests:     %d (half debit / half credit)\n", *n)
	fmt.Printf("concurrency:  %d\n", *concurrency)
	fmt.Printf("elapsed:      %s\n", elapsed.Round(time.Millisecond))
	fmt.Printf("rps:          %.1f\n", float64(*n)/elapsed.Seconds())
	fmt.Printf("success:      %d (debit=%d credit=%d)\n", okCount.Load(), okDebit.Load(), okCredit.Load())
	fmt.Printf("failed:       %d\n", failCount.Load())
	fmt.Printf("dup tx ids:   %d\n", dupTx.Load())
	fmt.Printf("dup rx ids:   %d\n", dupRx.Load())
	fmt.Printf("rx mismatch:  %d\n", orphanRx.Load())
	fmt.Println("status codes:")
	statuses.Range(func(k, v any) bool {
		fmt.Printf("  %v: %d\n", k, v.(*atomic.Int64).Load())
		return true
	})

	if dupTx.Load() > 0 || dupRx.Load() > 0 || orphanRx.Load() > 0 {
		fmt.Println("\nCONCURRENCY ISSUES DETECTED")
		os.Exit(1)
	}
	if failCount.Load() > 0 {
		fmt.Println("\nSome requests failed (check Numerator/json-server)")
		os.Exit(2)
	}
	fmt.Println("\nOK: no duplicate IDs, all receivables linked, both payment methods exercised")
}

func payloadFor(method string) string {
	return fmt.Sprintf(`{
		"value": "100.00",
		"description": "loadtest",
		"method": %q,
		"cardNumber": "4111111111111111",
		"cardHolderName": "Load Test",
		"cardExpirationDate": "04/28",
		"cardCvv": "123"
	}`, method)
}

func postTransaction(client *http.Client, baseURL, payload string) (int, *createResponse, error) {
	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		baseURL+"/transactions",
		bytes.NewBufferString(payload),
	)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Correlation-ID", fmt.Sprintf("load-%d", time.Now().UnixNano()))

	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		return resp.StatusCode, nil, fmt.Errorf("status %d: %s", resp.StatusCode, string(b))
	}
	var cre createResponse
	if err := json.Unmarshal(b, &cre); err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, &cre, nil
}

func incrStatus(m *sync.Map, code int) {
	actual, _ := m.LoadOrStore(code, &atomic.Int64{})
	actual.(*atomic.Int64).Add(1)
}
