// Copyright 2026 Sneat
// Package vendorpay defines Bookius's provider-neutral vendor payment port.
package vendorpay

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

var ErrMalformedRef = errors.New("vendorpay: empty or malformed commitment ref")

type Invoice struct {
	CommitmentID string
	AmountCents  int64
	Currency     string
	Description  string
}
type SettleResult struct {
	CommitmentID string
	AlreadyPaid  bool
}
type Service interface {
	LoadInvoice(context.Context, string) (Invoice, error)
	Settle(context.Context, string, string, time.Time) (SettleResult, error)
}

var mu sync.RWMutex
var service Service

func SetService(v Service) { mu.Lock(); defer mu.Unlock(); service = v }
func get() (Service, error) {
	mu.RLock()
	defer mu.RUnlock()
	if service == nil {
		return nil, errors.New("vendorpay: service is not configured")
	}
	return service, nil
}
func StartRef(id string) (string, bool) {
	if id == "" || strings.ContainsAny(id, "- /\\") {
		return "", false
	}
	for _, r := range id {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != ':' && r != '_' {
			return "", false
		}
	}
	return strings.ReplaceAll(id, ":", "-"), true
}
func CommitmentIDFromStartRef(ref string) (string, error) {
	if ref == "" || strings.ContainsAny(ref, " /\\") {
		return "", ErrMalformedRef
	}
	for _, r := range ref {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return "", ErrMalformedRef
		}
	}
	return strings.ReplaceAll(ref, "-", ":"), nil
}
func LoadForInvoice(ctx context.Context, id string) (Invoice, error) {
	if id == "" {
		return Invoice{}, ErrMalformedRef
	}
	s, e := get()
	if e != nil {
		return Invoice{}, e
	}
	return s.LoadInvoice(ctx, id)
}
func SettleOnPayment(ctx context.Context, id, charge string, now time.Time) (SettleResult, error) {
	if id == "" {
		return SettleResult{}, ErrMalformedRef
	}
	s, e := get()
	if e != nil {
		return SettleResult{}, e
	}
	return s.Settle(ctx, id, charge, now)
}
