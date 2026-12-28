// Package fixtures supplies synthetic source-provider data for KHoist tests.
package fixtures

import (
	_ "embed"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

//go:embed arango-deployment.json
var arangoDeployment []byte

// ArangoPublication builds fresh deployment status and publication metadata for a test.
func ArangoPublication(tb testing.TB) (*unstructured.Unstructured, metav1.ObjectMeta) {
	tb.Helper()
	cluster := &unstructured.Unstructured{}
	if err := cluster.UnmarshalJSON(arangoDeployment); err != nil {
		tb.Fatal(err)
	}

	return cluster, metav1.ObjectMeta{
		Name:      "lineage-reader",
		Namespace: "products",
		OwnerReferences: []metav1.OwnerReference{
			{
				APIVersion: "database.arangodb.com/v1",
				Kind:       "ArangoDeployment",
				Name:       "lineage",
				UID:        "graph-uid",
			},
		},
		Annotations: map[string]string{
			"data.devantler.tech/arango-publication": "v1",
			"data.devantler.tech/arango-user":        "catalog-reader",
			"data.devantler.tech/arango-database":    "catalog",
			"data.devantler.tech/arango-graph":       "lineage",
			"data.devantler.tech/arango-access":      "read-only",
			"data.devantler.tech/arango-collections": "products,relations",
		},
	}
}
