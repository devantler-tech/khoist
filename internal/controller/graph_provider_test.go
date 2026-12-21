package controller

import (
	"encoding/json"
	"testing"

	"github.com/devantler-tech/khoist/tests/source/fixtures"
	corev1 "k8s.io/api/core/v1"
)

// TestGraphReconciliation protects both zero-read disabled gates and independent current-spec source health.
func TestGraphReconciliation(t *testing.T) {
	t.Parallel()
	product := testProduct("graph-product")
	if err := json.Unmarshal(
		[]byte(
			`{"source":{"adapter":"arangodb/v1","engine":{"apiVersion":"engine-provider/v1","type":"graph","provider":"native"},"resourceRef":{"apiVersion":"database.arangodb.com/v1","kind":"ArangoDeployment","name":"lineage"},"connectionSecretRef":{"name":"lineage-reader"}},"inputs":[{"name":"missing","productRef":{"name":"missing","output":"query"}}]}`,
		),
		&product.Spec,
	); err != nil {
		t.Fatal(err)
	}
	cluster, metadata := fixtures.ArangoPublication(t)
	secret := &corev1.Secret{ObjectMeta: metadata}
	r, store := provisionedReconciler(t, product, cluster, secret)
	checkProviderReleaseGates(t, r, store, product)
	updateProviderStatusField(t, store, cluster, "appliedVersion", "old")
	checkProviderSourceReason(t, r, store, product, "SourceNotReady")
	updateProviderStatusField(
		t, store, cluster,
		"appliedVersion",
		"226d7bb3a616e388ca182310e0881c2d31bb8b43925a0f6ee624f3d80e77ea94",
	)
	checkProviderSourceReason(t, r, store, product, "SourceReady")
}
