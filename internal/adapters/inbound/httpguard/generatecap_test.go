package httpguard

import (
	"context"
	"errors"
	"testing"

	"github.com/Quinos2003/querylens/internal/core/domain"
	"github.com/Quinos2003/querylens/internal/core/ports"
)

type countingSQL struct {
	ports.SQLService
	generated, ran int
}

func (c *countingSQL) GenerateSQL(context.Context, string, []string) (ports.GenerateResult, error) {
	c.generated++
	return ports.GenerateResult{}, nil
}

func (c *countingSQL) RunQuery(context.Context, string, int) (domain.QueryResult, error) {
	c.ran++
	return domain.QueryResult{}, nil
}

func TestCapGenerateOnlyLimitsGeneration(t *testing.T) {
	inner := &countingSQL{}
	svc := CapGenerate(inner, NewDailyCap(1))
	ctx := context.Background()
	if _, err := svc.GenerateSQL(ctx, "q", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GenerateSQL(ctx, "q", nil); !errors.Is(err, ErrDailyCapReached) {
		t.Fatalf("second generate: err = %v", err)
	}
	for range 3 {
		if _, err := svc.RunQuery(ctx, "select 1", 10); err != nil {
			t.Fatal(err)
		}
	}
	if inner.generated != 1 || inner.ran != 3 {
		t.Fatalf("generated=%d ran=%d", inner.generated, inner.ran)
	}
}
