package fakeembed

import (
	"context"
	"math"
	"testing"
)

func cos(a, b []float32) float64 {
	var d float64
	for i := range a {
		d += float64(a[i] * b[i])
	}
	return d
}

func TestDeterministicNormalisedAndSemanticEnough(t *testing.T) {
	e := New(256)
	v, _ := e.Embed(context.Background(), []string{
		"failed payments by merchant",
		"Table public.transactions: UPI payment transactions with status FAILED and merchant_id",
		"Table public.users: app users with KYC tier",
		"failed payments by merchant",
		"",
	})
	var n float64
	for _, x := range v[0] {
		n += float64(x * x)
	}
	if math.Abs(n-1) > 1e-5 {
		t.Fatalf("not normalised: %f", n)
	}
	if cos(v[0], v[3]) < 0.9999 {
		t.Fatal("not deterministic")
	}
	if cos(v[0], v[1]) <= cos(v[0], v[2]) {
		t.Fatalf("expected transactions closer than users: %f vs %f", cos(v[0], v[1]), cos(v[0], v[2]))
	}
	if len(v[4]) != 256 || v[4][0] != 1 {
		t.Fatal("empty text must still produce a unit vector")
	}
}
