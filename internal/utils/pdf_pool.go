package utils

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// pdfSemaphore restricts max parallel PDF rendering goroutines to 5 to prevent CPU and memory spikes.
var pdfSemaphore = make(chan struct{}, 5) // Max 5 concurrent PDF generation tasks

type cachedPDFItem struct {
	data      []byte
	expiresAt time.Time
}

var (
	pdfCacheMu sync.RWMutex
	pdfCache   = make(map[string]cachedPDFItem)
)

// GetCachedPDF retrieves cached PDF bytes by key if still valid (sub-millisecond instant delivery).
func GetCachedPDF(key string) ([]byte, bool) {
	pdfCacheMu.RLock()
	defer pdfCacheMu.RUnlock()
	item, ok := pdfCache[key]
	if !ok || time.Now().After(item.expiresAt) {
		return nil, false
	}
	return item.data, true
}

// InvalidateCachedPDF removes a specific cached PDF key from memory.
func InvalidateCachedPDF(key string) {
	pdfCacheMu.Lock()
	defer pdfCacheMu.Unlock()
	delete(pdfCache, key)
}

// InvalidateCachedPDFByPrefix removes any cached PDF whose key begins with a prefix (e.g. "khata_stmt:shopID:").
func InvalidateCachedPDFByPrefix(prefix string) {
	pdfCacheMu.Lock()
	defer pdfCacheMu.Unlock()
	for k := range pdfCache {
		if strings.HasPrefix(k, prefix) {
			delete(pdfCache, k)
		}
	}
}

// SetCachedPDF stores rendered PDF bytes with a given TTL to avoid re-rendering under traffic surges.
func SetCachedPDF(key string, data []byte, ttl time.Duration) {
	if len(data) == 0 {
		return
	}
	pdfCacheMu.Lock()
	defer pdfCacheMu.Unlock()

	// Sweep expired entries when cache exceeds 500 items to avoid unbounded memory growth
	if len(pdfCache) >= 500 {
		now := time.Now()
		for k, v := range pdfCache {
			if now.After(v.expiresAt) {
				delete(pdfCache, k)
			}
		}
	}
	if len(pdfCache) >= 500 {
		return
	}

	pdfCache[key] = cachedPDFItem{
		data:      data,
		expiresAt: time.Now().Add(ttl),
	}
}

// RenderPDFWithConcurrencyLimit executes a single PDF generator function within a bounded concurrency semaphore pool of 5 workers.
func RenderPDFWithConcurrencyLimit(ctx context.Context, renderFunc func() ([]byte, error)) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()

	select {
	case pdfSemaphore <- struct{}{}:
		defer func() { <-pdfSemaphore }()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return renderFunc()
	case <-timer.C:
		return nil, fmt.Errorf("pdf generator service busy, please try again in a moment")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type BatchPDFJob struct {
	ID         string
	RenderFunc func() ([]byte, error)
}

type BatchPDFResult struct {
	ID   string
	Data []byte
	Err  error
}

// RenderBatchPDFsConcurrently processes a slice of PDF render jobs concurrently using Goroutines & Channels.
// This is ideal for downloading multiple invoices or generating bulk reports in parallel.
func RenderBatchPDFsConcurrently(ctx context.Context, jobs []BatchPDFJob) ([]BatchPDFResult, error) {
	if len(jobs) == 0 {
		return nil, nil
	}

	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	results := make([]BatchPDFResult, len(jobs))
	resultsChan := make(chan struct {
		index int
		res   BatchPDFResult
	}, len(jobs))

	var wg sync.WaitGroup

	for i, job := range jobs {
		wg.Add(1)
		go func(idx int, j BatchPDFJob) {
			defer wg.Done()

			if ctx != nil && ctx.Err() != nil {
				resultsChan <- struct {
					index int
					res   BatchPDFResult
				}{
					index: idx,
					res:   BatchBatchPDFResult(j.ID, nil, ctx.Err()),
				}
				return
			}

			pdfBytes, err := RenderPDFWithConcurrencyLimit(ctx, j.RenderFunc)
			resultsChan <- struct {
				index int
				res   BatchPDFResult
			}{
				index: idx,
				res: BatchPDFResult{
					ID:   j.ID,
					Data: pdfBytes,
					Err:  err,
				},
			}
		}(i, job)
	}

	wg.Wait()
	close(resultsChan)

	for item := range resultsChan {
		results[item.index] = item.res
	}

	return results, nil
}

func BatchBatchPDFResult(id string, data []byte, err error) BatchPDFResult {
	return BatchPDFResult{ID: id, Data: data, Err: err}
}
