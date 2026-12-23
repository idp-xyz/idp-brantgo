package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// The words of a tenant's export must match the archive: edit the archive files and run `make words`.
func TestGeneratedWordsMatchTheArchive(t *testing.T) {
	root := filepath.Join("..", "..")
	want, err := Generate(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, Target))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is stale; run make words", Target)
	}
}

func TestSnake(t *testing.T) {
	for name, want := range map[string]string{"QuoteApproval": "quote_approval", "CustomerRFQ": "customer_rfq", "GLVoucher": "gl_voucher", "Sales Order": "sales_order"} {
		if got := snake(name); got != want {
			t.Errorf("snake(%q) = %q, want %q", name, got, want)
		}
	}
}
