package controller

import (
	"encoding/json"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// TestDocumentProviderReconciliation uses the actual registry through both release gates and independent source status.
func TestDocumentProviderReconciliation(t *testing.T) {
	t.Parallel()
	product := testProduct("document-product")
	if err := json.Unmarshal(
		[]byte(
			`{"source":{"adapter":"percona-mongodb/v1","engine":{"apiVersion":"engine-provider/v1","type":"document","provider":"native"},"resourceRef":{"apiVersion":"psmdb.percona.com/v1","kind":"PerconaServerMongoDB","name":"documents"},"connectionSecretRef":{"name":"documents-reader"}},"inputs":[{"name":"missing","productRef":{"name":"missing","output":"query"}}]}`,
		),
		&product.Spec,
	); err != nil {
		t.Fatal(err)
	}
	cluster := &unstructured.Unstructured{}
	if err := cluster.UnmarshalJSON(
		[]byte(
			`{"apiVersion":"psmdb.percona.com/v1","kind":"PerconaServerMongoDB","metadata":{"name":"documents","namespace":"products","uid":"document-uid"},"spec":{"crVersion":"1.23.0","replsets":[{"name":"rs0","size":3}],"users":[{"name":"catalog-reader","db":"admin","passwordSecretRef":{"name":"documents-reader"},"roles":[{"name":"read","db":"catalog"}]}]},"status":{"state":"ready","size":3,"ready":3}}`,
		),
	); err != nil {
		t.Fatal(err)
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "documents-reader",
			Namespace: "products",
			OwnerReferences: []metav1.OwnerReference{
				{
					APIVersion: "psmdb.percona.com/v1",
					Kind:       "PerconaServerMongoDB",
					Name:       "documents",
					UID:        "document-uid",
				},
			},
		},
	}
	r, store := provisionedReconciler(t, product, cluster, secret)
	checkProviderReleaseGates(t, r, store, product)
	updateProviderStatusField(t, store, cluster, "ready", int64(2))
	checkProviderSourceReason(t, r, store, product, "SourceNotReady")
	updateProviderStatusField(t, store, cluster, "ready", int64(3))
	checkProviderSourceReason(t, r, store, product, "SourceReady")
}
