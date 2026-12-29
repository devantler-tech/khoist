// Package controller reconciles data-product desired state.
package controller

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	datav1alpha1 "github.com/devantler-tech/khoist/api/v1alpha1"
	connectorv1 "github.com/devantler-tech/khoist/internal/connector/v1"
	providerv1 "github.com/devantler-tech/khoist/internal/provider/v1"
	provisionerv1 "github.com/devantler-tech/khoist/internal/provisioner/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// DataProductReconciler reports whether a product's composed inputs are ready.
type DataProductReconciler struct {
	backoff *apiBackoff
	client.Client
	Scheme *runtime.Scheme
	// SourceReader bypasses the cache for external resources and Secret metadata.
	SourceReader client.Reader
	// SourceProvider supplies versioned dispatch with separately configured, bounded engine reads.
	SourceProvider providerv1.Provider
	// SourcesEnabled evaluates the default-off provisioned-sources release flag.
	SourcesEnabled func(context.Context) bool
	// EngineProvidersEnabled evaluates the independent default-off engine-provider release gate.
	EngineProvidersEnabled func(context.Context) bool
	// ConnectorReader performs uncached, scoped workload reads.
	ConnectorReader client.Reader
	// ConnectorsEnabled evaluates the default-off connector-readiness release flag.
	ConnectorsEnabled func(context.Context) bool
	// ContractsEnabled evaluates the default-off contract-readiness release flag.
	ContractsEnabled func(context.Context) bool
	// CompositionEnabled evaluates the default-off graph and compatibility release flag.
	CompositionEnabled func(context.Context) bool
	// APIBackoffEnabled evaluates the default-off shared outage pause once, at setup.
	APIBackoffEnabled func(context.Context) bool
	// ObservationInterval separates repeated reads of dependencies that send no events.
	// Zero selects DefaultObservationInterval.
	ObservationInterval time.Duration
	// Set only when the operator opts in to readiness diagnostics.
	recorder events.EventRecorder
}

// DefaultObservationInterval is how often the controller reads dependencies that send no events.
const DefaultObservationInterval = 30 * time.Second

// observationInterval returns the configured interval or the default.
func (r *DataProductReconciler) observationInterval() time.Duration {
	if r.ObservationInterval > 0 {
		return r.ObservationInterval
	}

	return DefaultObservationInterval
}

const producerIndexField = "spec.inputs.producer"

// indexProductInputs gives the manager cache one reverse edge per producer,
// even when several inputs select different outputs of the same product.
func indexProductInputs(obj client.Object) []string {
	product, ok := obj.(*datav1alpha1.DataProduct)
	if !ok || len(product.Spec.Inputs) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	keys := make([]string, 0, len(product.Spec.Inputs))
	for _, input := range product.Spec.Inputs {
		ref := resolvedReference(product, input.ProductRef)
		if ref.Namespace != product.Namespace || ref.Name == "" || seen[ref.Name] {
			continue
		}
		seen[ref.Name] = true
		keys = append(keys, ref.Namespace+"/"+ref.Name)
	}
	return keys
}

// requestsForDependency follows reverse edges, including transitive consumers when composition is enabled.
func (r *DataProductReconciler) requestsForDependency(
	ctx context.Context,
	object client.Object,
) []reconcile.Request {
	producer, ok := object.(*datav1alpha1.DataProduct)
	if !ok {
		return nil
	}

	transitive := r.CompositionEnabled != nil && r.CompositionEnabled(ctx)
	root := client.ObjectKeyFromObject(producer)
	queue := []client.ObjectKey{root}
	// The primary watch already queues the changed product, including in cycles.
	seen := map[client.ObjectKey]bool{root: true}
	requests := make([]reconcile.Request, 0)
	for len(queue) != 0 {
		key := queue[0]
		queue = queue[1:]
		products := &datav1alpha1.DataProductList{}
		if err := r.List(ctx, products, client.InNamespace(key.Namespace),
			client.MatchingFields{producerIndexField: key.String()}); err != nil {
			logf.FromContext(ctx).
				Error(safeAPIError{cause: err}, "list consumers while mapping dependency event")
			continue
		}
		for i := range products.Items {
			consumer := client.ObjectKeyFromObject(&products.Items[i])
			if seen[consumer] {
				continue
			}
			seen[consumer] = true
			requests = append(requests, reconcile.Request{NamespacedName: consumer})
			if transitive {
				queue = append(queue, consumer)
			}
		}
	}

	sort.Slice(requests, func(left, right int) bool {
		return requests[left].String() < requests[right].String()
	})

	return requests
}

// SetupWithManager registers the product and dependency event watches.
func (r *DataProductReconciler) SetupWithManager(manager ctrl.Manager) error {
	if r.APIBackoffEnabled != nil && r.APIBackoffEnabled(context.Background()) {
		r.backoff = &apiBackoff{reader: manager.GetAPIReader()}
	}
	if err := manager.GetFieldIndexer().IndexField(
		context.Background(), &datav1alpha1.DataProduct{}, producerIndexField, indexProductInputs,
	); err != nil {
		return fmt.Errorf("index data product inputs: %w", err)
	}
	return ctrl.NewControllerManagedBy(manager).
		WithOptions(controller.Options{RateLimiter: r.retryLimiter(), MaxConcurrentReconciles: 1}).
		For(&datav1alpha1.DataProduct{}).
		Watches(&datav1alpha1.DataProduct{}, handler.EnqueueRequestsFromMapFunc(r.requestsForDependency)).
		Named("data-product").
		Complete(r)
}

// Bound the burst of fast retries after a failed API operation. The queue
// forgets the failure count on success. A long outage must still self-heal.
func (r *DataProductReconciler) retryLimiter() workqueue.TypedRateLimiter[ctrl.Request] {
	return workqueue.NewTypedItemExponentialFailureRateLimiter[ctrl.Request](
		250*time.Millisecond, r.observationInterval(),
	)
}

// +kubebuilder:rbac:groups=data.devantler.tech,resources=dataproducts,verbs=get;list;watch
// +kubebuilder:rbac:groups=data.devantler.tech,resources=dataproducts/status,verbs=get;update;patch

// Reconcile evaluates one DataProduct.
func (r *DataProductReconciler) Reconcile(
	ctx context.Context,
	request ctrl.Request,
) (ctrl.Result, error) {
	if !r.backoff.waitForAPI(ctx) {
		return ctrl.Result{}, nil
	}
	defer r.backoff.finishAPIWork()
	result, err := r.reconcile(ctx, request)
	if delay := r.backoff.apiRetry(ctx, request.NamespacedName, err); delay > 0 {
		return ctrl.Result{RequeueAfter: delay}, nil
	}
	if err != nil {
		// controller-runtime logs this error and ignores a simultaneous poll.
		return ctrl.Result{}, safeAPIError{cause: err}
	}
	return result, nil
}

func (r *DataProductReconciler) reconcile(
	ctx context.Context,
	request ctrl.Request,
) (ctrl.Result, error) {
	product := &datav1alpha1.DataProduct{}
	if err := readProduct(ctx, r.Client, request.NamespacedName, product); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}

		return ctrl.Result{}, err
	}
	previousStatus := product.DeepCopy().Status
	result := ctrl.Result{}
	if !product.DeletionTimestamp.IsZero() {
		// A finalizer can keep this object visible. Withdraw our previous
		// observations without touching its independently owned resources.
		product.Status.Inputs = nil
		for _, kind := range []string{
			datav1alpha1.ConditionSourceReady, datav1alpha1.ConditionConnectorReady,
			datav1alpha1.ConditionContractsReady, datav1alpha1.ConditionCompositionReady,
		} {
			meta.RemoveStatusCondition(&product.Status.Conditions, kind)
		}
		setReadiness(
			product,
			metav1.ConditionFalse,
			"ProductDeleting",
			"This product is being deleted.",
		)
		return result, r.updateStatusIfChanged(ctx, product, previousStatus)
	}
	r.observeConnector(ctx, product)
	r.observeContracts(ctx, product)
	sourceObservation := r.observeSource(ctx, product)
	compositionError := r.observeComposition(ctx, product)
	composition := meta.FindStatusCondition(
		product.Status.Conditions,
		datav1alpha1.ConditionCompositionReady,
	)
	// A producer event can be lost when listing consumers fails. Plain
	// references need the same safety poll as versioned compositions.
	if len(product.Spec.Inputs) != 0 {
		result.RequeueAfter = r.observationInterval()
	}
	if product.Spec.Connector != nil || len(product.Spec.ContractChecks) != 0 {
		result.RequeueAfter = r.observationInterval()
	}
	if product.Spec.Source != nil {
		result.RequeueAfter = r.observationInterval()
		if !sourceObservation.Ready {
			setReadiness(
				product,
				metav1.ConditionFalse,
				sourceObservation.Reason,
				sourceObservation.Message,
			)
			return result, errors.Join(
				compositionError, r.updateStatusIfChanged(ctx, product, previousStatus),
			)
		}
	}

	inputs := product.Spec.Inputs
	if composition != nil {
		if composition.Status != metav1.ConditionTrue {
			setReadiness(product, metav1.ConditionFalse, composition.Reason, composition.Message)
			return result, errors.Join(
				compositionError, r.updateStatusIfChanged(ctx, product, previousStatus),
			)
		}
		inputs = nil
	}
	inputCtx, cancel := context.WithTimeout(ctx, productReadTimeout)
	defer cancel()
	// All selected outputs of one producer must exist in the same revision.
	producers := make(map[client.ObjectKey]*datav1alpha1.DataProduct)
	for _, input := range inputs {
		namespace := input.ProductRef.Namespace
		if namespace == "" {
			namespace = product.Namespace
		}
		if namespace != product.Namespace {
			setReadiness(
				product,
				metav1.ConditionFalse,
				"CrossNamespaceDependencyDenied",
				"Dependencies require producers in the same namespace; cross-namespace producer authorization is not supported.",
			)
			return result, r.updateStatusIfChanged(ctx, product, previousStatus)
		}

		dependencyKey := client.ObjectKey{Name: input.ProductRef.Name, Namespace: namespace}
		dependency := producers[dependencyKey]
		if dependency == nil {
			dependency = &datav1alpha1.DataProduct{}
			if err := readProduct(inputCtx, r.Client, dependencyKey, dependency); err != nil {
				if apierrors.IsNotFound(err) {
					setReadiness(
						product,
						metav1.ConditionFalse,
						"DependencyNotFound",
						fmt.Sprintf(
							"Input %q references missing DataProduct %s/%s.",
							input.Name,
							namespace,
							input.ProductRef.Name,
						),
					)

					return result, r.updateStatusIfChanged(ctx, product, previousStatus)
				}

				setReadiness(
					product,
					metav1.ConditionFalse,
					"DependencyUnavailable",
					fmt.Sprintf("Input %q: %s", input.Name, apiFailureMessage(err)),
				)
				return result, errors.Join(
					err,
					r.updateStatusIfChanged(ctx, product, previousStatus),
				)
			}
			producers[dependencyKey] = dependency
		}

		if !producerReady(dependency) {
			setReadiness(
				product,
				metav1.ConditionFalse,
				"DependencyNotReady",
				fmt.Sprintf(
					"Input %q references DataProduct %s/%s, which is not Ready.",
					input.Name,
					namespace,
					input.ProductRef.Name,
				),
			)

			return result, r.updateStatusIfChanged(ctx, product, previousStatus)
		}

		if !hasOutput(dependency, input.ProductRef.Output) {
			setReadiness(
				product,
				metav1.ConditionFalse,
				"OutputNotFound",
				fmt.Sprintf(
					"Input %q references missing output %q on DataProduct %s/%s.",
					input.Name,
					input.ProductRef.Output,
					namespace,
					input.ProductRef.Name,
				),
			)

			return result, r.updateStatusIfChanged(ctx, product, previousStatus)
		}
	}

	if connector := meta.FindStatusCondition(
		product.Status.Conditions,
		datav1alpha1.ConditionConnectorReady,
	); connector != nil &&
		connector.Status != metav1.ConditionTrue {
		setReadiness(product, metav1.ConditionFalse, connector.Reason, connector.Message)
		return result, r.updateStatusIfChanged(ctx, product, previousStatus)
	}

	if contracts := meta.FindStatusCondition(
		product.Status.Conditions,
		datav1alpha1.ConditionContractsReady,
	); contracts != nil &&
		contracts.Status != metav1.ConditionTrue {
		setReadiness(product, metav1.ConditionFalse, contracts.Reason, contracts.Message)
		return result, r.updateStatusIfChanged(ctx, product, previousStatus)
	}

	setReadiness(
		product,
		metav1.ConditionTrue,
		"DependenciesReady",
		"All referenced data products and output ports are ready.",
	)

	if err := r.updateStatusIfChanged(ctx, product, previousStatus); err != nil {
		return ctrl.Result{}, err
	}

	return result, nil
}

// observeSource refreshes typed source readiness even when composition or another capability blocks readiness.
func (r *DataProductReconciler) observeSource(
	ctx context.Context,
	product *datav1alpha1.DataProduct,
) provisionerv1.Observation {
	if product.Spec.Source == nil {
		meta.RemoveStatusCondition(&product.Status.Conditions, datav1alpha1.ConditionSourceReady)
		return provisionerv1.Observation{Ready: true}
	}
	source := *product.Spec.Source
	reportSource := source.Engine != nil || r.recorder != nil
	if !reportSource {
		meta.RemoveStatusCondition(&product.Status.Conditions, datav1alpha1.ConditionSourceReady)
	}
	observation := provisionerv1.Observation{
		Reason:  "SourceFeatureDisabled",
		Message: "Enable the provisioned-sources feature to observe this product's source.",
	}
	if r.SourcesEnabled != nil && r.SourcesEnabled(ctx) {
		if source.Engine != nil &&
			(r.EngineProvidersEnabled == nil || !r.EngineProvidersEnabled(ctx)) {
			observation = provisionerv1.Observation{
				Reason:  "EngineProviderFeatureDisabled",
				Message: "Enable engine-providers to observe this product's selected engine.",
			}
		} else {
			provider := r.SourceProvider
			if provider == nil {
				provider = &providerv1.Registry{Reader: r.SourceReader, Mapper: r.RESTMapper()}
			}
			observation = provider.Observe(ctx, product.Namespace, source)
		}
	}
	if reportSource {
		status := metav1.ConditionFalse
		if observation.Ready {
			status = metav1.ConditionTrue
		}
		meta.SetStatusCondition(
			&product.Status.Conditions,
			metav1.Condition{
				Type:               datav1alpha1.ConditionSourceReady,
				Status:             status,
				ObservedGeneration: product.Generation,
				Reason:             observation.Reason,
				Message:            observation.Message,
			},
		)
	}
	return observation
}

// observeConnector refreshes its independent condition even when other capabilities block aggregate readiness.
func (r *DataProductReconciler) observeConnector(
	ctx context.Context,
	product *datav1alpha1.DataProduct,
) {
	if product.Spec.Connector == nil {
		meta.RemoveStatusCondition(&product.Status.Conditions, datav1alpha1.ConditionConnectorReady)
		return
	}
	observation := connectorv1.Observation{
		Reason:  "ConnectorFeatureDisabled",
		Message: "Enable connector-readiness to observe this product's connector Deployment.",
	}
	if r.ConnectorsEnabled != nil && r.ConnectorsEnabled(ctx) {
		observer := &connectorv1.Deployment{Reader: r.ConnectorReader}
		observation = observer.Observe(ctx, product.Namespace, *product.Spec.Connector)
	}
	status := metav1.ConditionFalse
	if observation.Ready {
		status = metav1.ConditionTrue
	}
	meta.SetStatusCondition(&product.Status.Conditions, metav1.Condition{
		Type:               datav1alpha1.ConditionConnectorReady,
		Status:             status,
		ObservedGeneration: product.Generation,
		Reason:             observation.Reason,
		Message:            observation.Message,
	})
}

func (r *DataProductReconciler) updateStatusIfChanged(
	ctx context.Context,
	product *datav1alpha1.DataProduct,
	previous datav1alpha1.DataProductStatus,
) error {
	if apiequality.Semantic.DeepEqual(previous, product.Status) {
		return nil
	}

	writeCtx, cancel := context.WithTimeout(ctx, productReadTimeout)
	defer cancel()
	if err := r.Status().Update(writeCtx, product); err != nil {
		return client.IgnoreNotFound(err)
	}
	r.backoff.resumeAPI()
	r.reportTransitions(product, previous)
	return nil
}

func hasOutput(product *datav1alpha1.DataProduct, outputName string) bool {
	for _, output := range product.Spec.Outputs {
		if output.Name == outputName {
			return true
		}
	}

	return false
}

func setReadiness(
	product *datav1alpha1.DataProduct,
	status metav1.ConditionStatus,
	reason, message string,
) {
	product.Status.ObservedGeneration = product.Generation
	meta.SetStatusCondition(&product.Status.Conditions, metav1.Condition{
		Type:               datav1alpha1.ConditionReady,
		Status:             status,
		ObservedGeneration: product.Generation,
		LastTransitionTime: metav1.Now(),
		Reason:             reason,
		Message:            message,
	})
}
