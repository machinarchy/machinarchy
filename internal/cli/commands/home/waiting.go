package home

import (
	"context"

	"github.com/machinarchy/machinarchy/internal/cli/api"
)

// addWaiting lists the held runs that somebody else started. A failed read
// says nothing: the screen is not the place that decides.
func addWaiting(ctx context.Context, client api.Client, userID int, doc *homeDocument) {
	budget, cancel := context.WithTimeout(ctx, homeBudget)
	defer cancel()
	page, err := client.ListOperations(budget, api.OperationQuery{State: "PendingApproval", Limit: homeHeldLimit})
	if err != nil {
		return
	}
	for _, run := range page.Items {
		if run.CreatedBy != nil && run.CreatedBy.UserID != userID {
			doc.Waiting = append(doc.Waiting, homeRun{ID: run.ID, State: run.State, Targets: run.Targets, CreatedAt: run.CreatedAt})
		}
	}
	doc.MoreWaiting = page.NextCursor != ""
}
