// Package ingest wires the LLM extraction to persistence, shared by CLI and web upload.
package ingest

import (
	"context"
	"fmt"

	"pfa/internal/llm"
	"pfa/internal/receipt"
	"pfa/internal/store"
)

type Service struct {
	llm         *llm.Client
	store       *store.Store
	submittedBy string
}

func New(client *llm.Client, st *store.Store, submittedBy string) *Service {
	if submittedBy == "" {
		submittedBy = "Dennis"
	}
	return &Service{llm: client, store: st, submittedBy: submittedBy}
}

// ErrDuplicate is returned when a receipt matching an already-ingested one is
// detected. ExistingID points at the receipt already in the system.
type ErrDuplicate struct{ ExistingID int64 }

func (e ErrDuplicate) Error() string {
	return fmt.Sprintf("duplicate of receipt #%d", e.ExistingID)
}

// IngestImage extracts, parses, and stores one receipt image. Returns the new receipt ID.
// It rejects duplicates: first by image content hash (before the LLM call, to save cost),
// then by the receipt's printed-number fingerprint after extraction. On a duplicate it
// returns an ErrDuplicate carrying the existing receipt's ID.
func (s *Service) IngestImage(ctx context.Context, imagePath string) (int64, *store.Receipt, error) {
	sha, err := receipt.ComputeImageSHA(imagePath)
	if err != nil {
		return 0, nil, fmt.Errorf("hash %s: %w", imagePath, err)
	}
	if existing, err := s.store.FindByImageSHA(ctx, sha); err != nil {
		return 0, nil, fmt.Errorf("dedup check %s: %w", imagePath, err)
	} else if existing != 0 {
		return 0, nil, ErrDuplicate{ExistingID: existing}
	}

	res, err := s.llm.ExtractImage(ctx, imagePath)
	if err != nil {
		return 0, nil, fmt.Errorf("extract %s: %w", imagePath, err)
	}
	r, ex := receipt.FromExtraction(res, imagePath, s.submittedBy)
	r.ImageSHA256 = sha
	r.DedupKey = receipt.ComputeDedupKey(r)

	if existing, err := s.store.FindByDedupKey(ctx, r.DedupKey); err != nil {
		return 0, nil, fmt.Errorf("dedup check %s: %w", imagePath, err)
	} else if existing != 0 {
		return 0, nil, ErrDuplicate{ExistingID: existing}
	}

	id, err := s.store.CreateReceipt(ctx, r, ex)
	if err != nil {
		return 0, nil, fmt.Errorf("store %s: %w", imagePath, err)
	}
	r.ID = id
	return id, r, nil
}
