package site

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
)

func newCertificateStore(t *testing.T) (*CertificateStore, *Store) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	w, err := writer.Open(db.SQL(), writer.Options{})
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	w.Start(context.Background())
	t.Cleanup(func() {
		w.Close()
		db.Close()
	})
	return NewCertificateStore(db.SQL(), w, nil), NewStore(db.SQL(), w, nil)
}

func TestCertificateStoreRoundTrip(t *testing.T) {
	cs, _ := newCertificateStore(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	c := Certificate{
		SiteID:            "blog",
		PrimaryDomain:     "example.com",
		Domains:           []string{"example.com", "www.example.com"},
		Status:            CertificateValid,
		NotBefore:         now.Add(-time.Hour),
		NotAfter:          now.Add(90 * 24 * time.Hour),
		Serial:            "01",
		FingerprintSHA256: "ab",
		IssuedAt:          now,
		UpdatedAt:         now,
	}
	if err := cs.SaveCertificate(ctx, c); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := cs.GetCertificate(ctx, "blog")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.PrimaryDomain != "example.com" || got.Status != CertificateValid {
		t.Fatalf("certificate = %+v", got)
	}
	if len(got.Domains) != 2 || !got.NotAfter.Equal(c.NotAfter) {
		t.Fatalf("round trip lost a field: %+v", got)
	}
	if got.Expired(now) {
		t.Fatal("a future certificate is expired")
	}
	if !got.DueForRenewal(c.NotAfter.Add(-29*24*time.Hour), 30*24*time.Hour) {
		t.Fatal("the certificate is not due inside the renewal window")
	}
	if got.DueForRenewal(c.NotAfter.Add(-31*24*time.Hour), 30*24*time.Hour) {
		t.Fatal("the certificate is due outside the renewal window")
	}
}

func TestCertificateStoreUpdateAndDelete(t *testing.T) {
	cs, _ := newCertificateStore(t)
	ctx := context.Background()
	if err := cs.SaveCertificate(ctx, Certificate{SiteID: "blog", Status: CertificatePending}); err != nil {
		t.Fatal(err)
	}
	if err := cs.SaveCertificate(ctx, Certificate{SiteID: "blog", Status: CertificateError, LastError: "boom"}); err != nil {
		t.Fatal(err)
	}
	got, err := cs.GetCertificate(ctx, "blog")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != CertificateError || got.LastError != "boom" {
		t.Fatalf("update did not land: %+v", got)
	}
	list, err := cs.ListCertificates(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if err := cs.DeleteCertificate(ctx, "blog"); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.GetCertificate(ctx, "blog"); !errors.Is(err, ErrCertificateNotFound) {
		t.Fatalf("err = %v, want ErrCertificateNotFound", err)
	}
}
