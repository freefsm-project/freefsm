package statusflow

import "testing"

func TestFixedCategorySemanticsIgnoreEditableLabels(t *testing.T) {
	for _, key := range []CategoryKey{JobNew, JobTravelTime, JobInProgress, JobPending, JobCompleted, JobCanceled} {
		if IsClosed(key) {
			t.Fatalf("%s cannot close a Job; archive controls read-only access", key)
		}
	}
	if !CountsAsCompletion(JobCompleted) || CountsAsCompletion(JobCanceled) {
		t.Fatal("only Completed counts as Job completion")
	}
	if DefaultCreationCategory(Job) != JobNew || DefaultCreationCategory(Project) != ProjectNew ||
		DefaultCreationCategory(Estimate) != EstimateDraft || DefaultCreationCategory(Invoice) != InvoiceDraft {
		t.Fatal("creation defaults changed")
	}
	for _, category := range Categories {
		if category.ObjectType == Job && category.Closed {
			t.Fatalf("workflow catalog marks %s closed", category.Key)
		}
		if (category.Key == InvoicePaid || category.Key == InvoicePartiallyPaid) && category.Manual {
			t.Fatalf("payment category %s is manual", category.Key)
		}
	}
}
