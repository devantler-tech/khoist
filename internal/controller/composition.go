package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	datav1alpha1 "github.com/devantler-tech/khoist/api/v1alpha1"
	"github.com/devantler-tech/khoist/internal/observed"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/version"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	productReadTimeout     = 5 * time.Second
	maxCompositionProducts = 256
	maxCompositionEdges    = 1024
	maxCompositionDepth    = 64
	maxLineageBytes        = 64 << 10
)

// readProduct binds every response to both the request and its time budget.
// The caller's earlier deadline limits a whole input set, including graph reads.
func readProduct(
	ctx context.Context,
	reader client.Reader,
	key client.ObjectKey,
	product *datav1alpha1.DataProduct,
) error {
	ctx, cancel := context.WithTimeout(ctx, productReadTimeout)
	defer cancel()
	return observed.Get(ctx, reader, key, product)
}

var stableContractVersion = regexp.MustCompile(
	`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`,
)

type compositionObservation struct {
	reason, message string
	err             error
}

// observeComposition refreshes lineage independently of source and workload readiness.
func (r *DataProductReconciler) observeComposition(
	ctx context.Context,
	product *datav1alpha1.DataProduct,
) error {
	product.Status.Inputs = nil
	if len(product.Spec.Inputs) == 0 {
		meta.RemoveStatusCondition(
			&product.Status.Conditions,
			datav1alpha1.ConditionCompositionReady,
		)
		return nil
	}
	if r.CompositionEnabled == nil || !r.CompositionEnabled(ctx) {
		for _, input := range product.Spec.Inputs {
			if input.Contract != nil {
				setCompositionCondition(product, compositionObservation{
					reason:  "CompositionFeatureDisabled",
					message: "Enable composition to evaluate required input contracts.",
				})
				return nil
			}
		}
		meta.RemoveStatusCondition(
			&product.Status.Conditions,
			datav1alpha1.ConditionCompositionReady,
		)
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, productReadTimeout)
	defer cancel()
	graph := &compositionGraph{
		reader: r.Client,
		products: map[client.ObjectKey]*datav1alpha1.DataProduct{
			client.ObjectKeyFromObject(product): product,
		},
		visiting: map[client.ObjectKey]bool{},
		visited:  map[client.ObjectKey]bool{},
		heights:  map[client.ObjectKey]int{},
		missing:  map[client.ObjectKey]bool{},
	}
	observation := graph.visit(ctx, product, 0)
	if observation.reason == "" && graph.notReady != nil {
		observation = compositionObservation{
			reason: "DependencyNotReady",
			message: fmt.Sprintf(
				"DataProduct %s is not ready; wait for its current source and dependency observations.",
				*graph.notReady,
			),
		}
	}
	// Read only the already observed snapshot. A failed/limited traversal must not
	// start a second unbounded walk to populate status.
	if len(product.Spec.Inputs) <= maxCompositionEdges {
		lineageBytes := 2 // JSON array delimiters.
		for _, input := range product.Spec.Inputs {
			ref := resolvedReference(product, input.ProductRef)
			status := datav1alpha1.InputStatus{
				Name:       input.Name,
				ProductRef: ref,
				Reason:     "DependencyUnobserved",
			}
			if ref.Namespace != product.Namespace {
				status.Reason = "CrossNamespaceDependencyDenied"
			} else if producer := graph.products[client.ObjectKey{Namespace: ref.Namespace, Name: ref.Name}]; producer != nil {
				status.ProductID = producer.Spec.ID
				status.Version = producer.Spec.Version
				status.ObservedGeneration = producer.Generation
				status.Owner = &producer.Spec.Owner
				status.Output = findOutput(producer, ref.Output)
				status.Reason = inputCompatibility(input, producer)
				if !publicLineage(status) {
					status = datav1alpha1.InputStatus{
						Name: input.Name, ProductRef: ref, Reason: "DependencyMetadataInvalid",
					}
					if observation.reason == "" {
						observation = compositionObservation{
							reason: status.Reason,
							message: fmt.Sprintf(
								"Input %q needs public identity, owner and output URLs without credentials, query strings or fragments.",
								input.Name,
							),
						}
					}
				}
				if status.Reason == "" && !producerReady(producer) {
					status.Reason = "DependencyNotReady"
				}
				status.Ready = status.Reason == ""
				if status.Ready {
					status.Reason = "InputReady"
				}
			} else if graph.missing[client.ObjectKey{Namespace: ref.Namespace, Name: ref.Name}] {
				status.Reason = "DependencyNotFound"
			}
			encoded, err := json.Marshal(status)
			if err != nil {
				observation = compositionObservation{
					reason:  "DependencyUnavailable",
					message: "Input lineage could not be encoded.",
					err:     err,
				}
				product.Status.Inputs = nil
				break
			}
			lineageBytes += len(encoded) + 1
			if lineageBytes > maxLineageBytes {
				observation = compositionObservation{
					reason:  "CompositionLimitExceeded",
					message: "Observed lineage exceeds 64 KiB; shorten producer metadata or split the inputs.",
				}
				product.Status.Inputs = nil
				break
			}
			product.Status.Inputs = append(product.Status.Inputs, status)
		}
		sort.Slice(
			product.Status.Inputs,
			func(i, j int) bool { return product.Status.Inputs[i].Name < product.Status.Inputs[j].Name },
		)
	}
	if observation.reason == "" {
		for _, input := range product.Status.Inputs {
			if !input.Ready {
				observation = compositionObservation{
					reason: input.Reason,
					message: fmt.Sprintf(
						"Input %q requires a ready producer with a compatible named output.",
						input.Name,
					),
				}
				break
			}
		}
	}
	setCompositionCondition(product, observation)
	return observation.err
}

// Lineage is copied to another object's public status. A URL may contain a
// password or a signed query even when it passed the HTTPS admission rule.
// Withhold the whole projection instead of manufacturing a different URL.
func publicLineage(input datav1alpha1.InputStatus) bool {
	if !strings.HasPrefix(input.ProductID, "urn:") && !publicLineageURL(input.ProductID) {
		return false
	}
	if input.Owner != nil && input.Owner.URL != "" && !publicLineageURL(input.Owner.URL) {
		return false
	}
	return input.Output == nil ||
		publicLineageURL(input.Output.URL) && publicLineageURL(input.Output.ContractURL)
}

func publicLineageURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" &&
		u.User == nil && !strings.ContainsAny(value, "?#\\")
}

type compositionGraph struct {
	notReady          *client.ObjectKey
	reader            client.Reader
	products          map[client.ObjectKey]*datav1alpha1.DataProduct
	visiting, visited map[client.ObjectKey]bool
	heights           map[client.ObjectKey]int
	missing           map[client.ObjectKey]bool
	edges             int
}

// visit checks structure and declared contracts before trusting any producer's Ready status.
func (g *compositionGraph) visit(
	ctx context.Context,
	product *datav1alpha1.DataProduct,
	depth int,
) compositionObservation {
	if err := observed.Err(ctx); err != nil {
		return compositionObservation{
			reason:  "DependencyUnavailable",
			message: "Composition observation timed out; it will be retried.",
			err:     err,
		}
	}
	key := client.ObjectKeyFromObject(product)
	if g.visiting[key] {
		return compositionObservation{
			reason: "DependencyCycle",
			message: fmt.Sprintf(
				"A dependency cycle includes DataProduct %s; remove a circular input reference.",
				key,
			),
		}
	}
	if g.visited[key] {
		if depth+g.heights[key] >= maxCompositionDepth {
			return compositionLimit()
		}
		return compositionObservation{}
	}
	if depth >= maxCompositionDepth || len(product.Spec.Inputs) > maxCompositionEdges-g.edges {
		return compositionLimit()
	}
	g.edges += len(product.Spec.Inputs)
	g.visiting[key] = true
	defer delete(g.visiting, key)
	for _, input := range product.Spec.Inputs {
		ref := resolvedReference(product, input.ProductRef)
		if ref.Namespace != product.Namespace {
			return compositionObservation{
				reason:  "CrossNamespaceDependencyDenied",
				message: "Composition requires producers in the same namespace; cross-namespace producer authorization is not supported.",
			}
		}
		producerKey := client.ObjectKey{Namespace: ref.Namespace, Name: ref.Name}
		producer := g.products[producerKey]
		if producer == nil {
			if len(g.products) >= maxCompositionProducts {
				return compositionLimit()
			}
			producer = &datav1alpha1.DataProduct{}
			if err := readProduct(ctx, g.reader, producerKey, producer); err != nil {
				if apierrors.IsNotFound(err) {
					g.missing[producerKey] = true
					return compositionObservation{
						reason: "DependencyNotFound",
						message: fmt.Sprintf(
							"Input %q on DataProduct %s references missing DataProduct %s.",
							input.Name,
							key,
							producerKey,
						),
					}
				}
				return compositionObservation{
					reason: "DependencyUnavailable",
					message: fmt.Sprintf(
						"Input %q on DataProduct %s: %s",
						input.Name,
						key,
						apiFailureMessage(err),
					),
					err: err,
				}
			}
			g.products[producerKey] = producer
		}
		if observation := g.visit(ctx, producer, depth+1); observation.reason != "" {
			return observation
		}
		g.heights[key] = max(g.heights[key], 1+g.heights[producerKey])
		if reason := inputCompatibility(input, producer); reason != "" {
			return compositionObservation{
				reason: reason,
				message: fmt.Sprintf(
					"Input %q on DataProduct %s does not match output %q on %s; check its protocol and stable contract version.",
					input.Name,
					key,
					ref.Output,
					producerKey,
				),
			}
		}
		if !producerReady(producer) && g.notReady == nil {
			g.notReady = &producerKey
		}
	}
	g.visited[key] = true
	return compositionObservation{}
}

// compositionLimit reports a stable, retryable boundary without exposing a partial graph as healthy.
func compositionLimit() compositionObservation {
	return compositionObservation{
		reason:  "CompositionLimitExceeded",
		message: "Composition exceeds 256 products, 1024 inputs, or 64 levels; split the dependency graph.",
	}
}

// resolvedReference makes an omitted namespace relative to the product declaring the input.
func resolvedReference(
	product *datav1alpha1.DataProduct,
	ref datav1alpha1.ProductReference,
) datav1alpha1.ProductReference {
	if ref.Namespace == "" {
		ref.Namespace = product.Namespace
	}
	return ref
}

// findOutput selects the declared port by name without following its external URLs.
func findOutput(product *datav1alpha1.DataProduct, name string) *datav1alpha1.OutputPort {
	for i := range product.Spec.Outputs {
		if product.Spec.Outputs[i].Name == name {
			return &product.Spec.Outputs[i]
		}
	}
	return nil
}

// DeclaredInputCompatibility checks only supplied public metadata, never producer readiness or schema contents.
func DeclaredInputCompatibility(
	input datav1alpha1.InputPort,
	producer *datav1alpha1.DataProduct,
) string {
	return inputCompatibility(input, producer)
}

// inputCompatibility checks the selected port and optional publisher-declared contract requirement.
func inputCompatibility(input datav1alpha1.InputPort, producer *datav1alpha1.DataProduct) string {
	output := findOutput(producer, input.ProductRef.Output)
	if output == nil {
		return "OutputNotFound"
	}
	if input.Contract == nil {
		return ""
	}
	if output.Protocol != input.Contract.Protocol ||
		!compatibleVersion(producer.Spec.Version, input.Contract.MinimumVersion) {
		return "ContractIncompatible"
	}
	return ""
}

// compatibleVersion accepts stable same-major upgrades, with exact matching before version one.
func compatibleVersion(actual, minimum string) bool {
	if !stableContractVersion.MatchString(actual) || !stableContractVersion.MatchString(minimum) {
		return false
	}
	a, err := version.ParseSemantic(actual)
	if err != nil {
		return false
	}
	m, err := version.ParseSemantic(minimum)
	if err != nil || a.Major() != m.Major() {
		return false
	}
	if a.Major() == 0 {
		return actual == minimum
	}
	return a.AtLeast(m)
}

// producerReady rejects stale success and products already being deleted.
func producerReady(product *datav1alpha1.DataProduct) bool {
	condition := meta.FindStatusCondition(product.Status.Conditions, datav1alpha1.ConditionReady)
	return product.DeletionTimestamp.IsZero() && condition != nil &&
		condition.Status == metav1.ConditionTrue &&
		condition.ObservedGeneration == product.Generation
}

// setCompositionCondition binds a bounded graph observation to the consumer's current generation.
func setCompositionCondition(
	product *datav1alpha1.DataProduct,
	observation compositionObservation,
) {
	status := metav1.ConditionFalse
	if observation.reason == "" {
		status = metav1.ConditionTrue
		observation.reason = "CompositionVerified"
		observation.message = "The dependency graph is acyclic and all inputs satisfy their declared contracts."
	}
	meta.SetStatusCondition(&product.Status.Conditions, metav1.Condition{
		Type:               datav1alpha1.ConditionCompositionReady,
		Status:             status,
		ObservedGeneration: product.Generation,
		Reason:             observation.reason,
		Message:            observation.message,
	})
}
