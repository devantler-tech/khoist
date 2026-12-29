package v1

import (
	"context"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The model tracks independent source and publication lifetimes. Replacement
// makes a live publication stale until its publisher binds it to the new UID.
// A failed read lasts one poll and must never hide a later state transition.
func TestSourceRecoveryModel(t *testing.T) {
	t.Parallel()
	seed := uint64(918)
	if value := os.Getenv("KHOIST_MODEL_SEED"); value != "" {
		parsed, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		seed = parsed
	}
	const sequences = 10_000
	t.Logf("KHOIST_MODEL_SEED=%d sequences=%d", seed, sequences)
	profiles := sourceProfiles()
	actions := []string{
		"denied",
		"wrong source",
		"timeout",
		"wrong publication",
		"delete",
		"replace",
		"withdraw",
		"republish",
		"rotate",
		"poll",
	}
	for index, profile := range profiles {
		resource, publication, source := completionFixture(t, profile)
		steps := sourceSteps(profile)
		for seq := index; seq < sequences; seq += len(profiles) {
			rng := rand.New(
				rand.NewPCG(seed, uint64(seq)),
			) // #nosec G404 -- Reproducible test sequences.
			trial := &sourceTrial{
				t:           t,
				RESTMapper:  databaseMapper(),
				resource:    resource.DeepCopy(),
				publication: publication.DeepCopy(),
			}
			registry := Registry{Reader: trial, LegacyReader: trial, Mapper: trial}
			deleting, withdrawn, stale := false, false, false
			trace := []string{actions[rng.IntN(2)], "", "", "", "recover"}
			for i, action := range trace {
				if action == "" {
					action = actions[rng.IntN(len(actions))]
					trace[i] = action
				}
				trial.trace = nil
				trial.fault = sourceFault{}
				now := metav1.Now()
				switch action {
				case "denied":
					trial.fault = sourceFault{
						step: sourceGET,
						read: func(context.Context, client.Object) error { return apierrors.NewUnauthorized(privateMarker) },
					}
				case "timeout":
					trial.fault = sourceFault{
						step: publicationGET,
						read: func(context.Context, client.Object) error { return apierrors.NewTimeoutError(privateMarker, 1) },
					}
				case "wrong source":
					trial.fault = sourceFault{step: sourceGET, read: otherNamespace}
				case "wrong publication":
					trial.fault = sourceFault{step: publicationGET, read: otherNamespace}
				case "delete":
					deleting = true
					trial.resource.SetDeletionTimestamp(&now)
				case "replace":
					deleting, stale = false, true
					trial.resource.SetUID(types.UID(strconv.Itoa(i)))
					trial.resource.SetDeletionTimestamp(nil)
				case "withdraw":
					withdrawn = true
					trial.publication.SetDeletionTimestamp(&now)
				case "rotate":
					trial.publication.ResourceVersion = strconv.Itoa(i)
				case "recover", "republish":
					if action == "recover" && deleting {
						deleting = false
						trial.resource.SetUID("replacement")
						trial.resource.SetDeletionTimestamp(nil)
					}
					withdrawn, stale = false, false
					trial.publication.SetDeletionTimestamp(nil)
					trial.publication.OwnerReferences[0].UID = trial.resource.GetUID()
				}
				want, reads := "SourceReady", steps
				switch {
				case action == "denied":
					want, reads = "SourceAccessDenied", steps[:len(steps)-1]
				case action == "wrong source":
					want, reads = "SourceUnavailable", steps[:len(steps)-1]
				case deleting:
					want, reads = "SourceDeleting", steps[:len(steps)-1]
				case action == "timeout" || action == "wrong publication":
					want = "SourceUnavailable"
				case withdrawn:
					want = "ConnectionNotPublished"
				case stale:
					want = "ConnectionOwnerMismatch"
				}
				got := registry.Observe(t.Context(), "products", source)
				if got.Reason != want || got.Ready != (want == "SourceReady") ||
					!slices.Equal(trial.trace, reads) ||
					got.Message == "" ||
					strings.Contains(got.Message, privateMarker) {
					t.Fatalf(
						"KHOIST_MODEL_SEED=%d sequence=%d %s steps=%v want %s via %v, got %s via %v",
						seed,
						seq,
						profile,
						trace[:i+1],
						want,
						reads,
						got.Reason,
						trial.trace,
					)
				}
			}
		}
	}
}

func otherNamespace(_ context.Context, obj client.Object) error {
	obj.SetNamespace("other")
	return nil
}
