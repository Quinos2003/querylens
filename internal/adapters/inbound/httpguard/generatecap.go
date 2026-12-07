package httpguard

import (
	"context"
	"errors"

	"github.com/Quinos2003/querylens/internal/core/ports"
)

// ErrDailyCapReached is returned once the day's generate_sql budget is spent.
var ErrDailyCapReached = errors.New("daily generate_sql limit reached; try again tomorrow (UTC) or write the SQL yourself and use run_query")

// CapGenerate limits GenerateSQL, the only call that spends LLM quota; the other methods pass through.
func CapGenerate(svc ports.SQLService, cap *DailyCap) ports.SQLService {
	return cappedSQL{SQLService: svc, cap: cap}
}

type cappedSQL struct {
	ports.SQLService
	cap *DailyCap
}

func (c cappedSQL) GenerateSQL(ctx context.Context, question string, tables []string) (ports.GenerateResult, error) {
	if !c.cap.Take() {
		return ports.GenerateResult{}, ErrDailyCapReached
	}
	return c.SQLService.GenerateSQL(ctx, question, tables)
}
