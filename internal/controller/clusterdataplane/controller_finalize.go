// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clusterdataplane

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/api/meta"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	gatewayClient "github.com/openriti-platform/openriti/internal/clients/gateway"
	"github.com/openriti-platform/openriti/internal/controller"
)

// ClusterDataPlaneCleanupFinalizer is the finalizer that is used to clean up clusterdataplane resources.
const ClusterDataPlaneCleanupFinalizer = "openriti.dev/clusterdataplane-cleanup"

// ensureFinalizer ensures that the finalizer is added to the clusterdataplane.
// The first return value indicates whether the finalizer was added to the clusterdataplane.
func (r *Reconciler) ensureFinalizer(ctx context.Context, clusterDataPlane *openritiv1alpha1.ClusterDataPlane) (bool, error) {
	// If the clusterdataplane is being deleted, no need to add the finalizer
	if !clusterDataPlane.DeletionTimestamp.IsZero() {
		return false, nil
	}

	if controllerutil.AddFinalizer(clusterDataPlane, ClusterDataPlaneCleanupFinalizer) {
		return true, r.Update(ctx, clusterDataPlane)
	}

	return false, nil
}

func (r *Reconciler) finalize(ctx context.Context, clusterDataPlane *openritiv1alpha1.ClusterDataPlane) (ctrl.Result, error) {
	logger := log.FromContext(ctx).WithValues("clusterdataplane", clusterDataPlane.Name)

	if !controllerutil.ContainsFinalizer(clusterDataPlane, ClusterDataPlaneCleanupFinalizer) {
		return ctrl.Result{}, nil
	}

	// Block deletion if the clusterdataplane is still used by any environment.
	refCount, err := r.countReferencingEnvironments(ctx, clusterDataPlane)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("failed to check environment references: %w", err)
	}
	if refCount > 0 {
		return r.waitForDeletion(ctx, clusterDataPlane,
			fmt.Sprintf("Deletion blocked: clusterdataplane is still referenced by %d environment(s)", refCount))
	}

	// Runs before the gateway notification, which disconnects the plane's agents.
	if r.PlaneClientProvider != nil && r.APIReader != nil {
		msg, err := controller.FinalizeClusterPlane(ctx, r.Client, r.APIReader,
			string(openritiv1alpha1.DataPlaneRefKindClusterDataPlane), clusterDataPlane.Name,
			func() (client.Client, error) { return r.PlaneClientProvider.ClusterDataPlaneClient(clusterDataPlane) })
		if err != nil {
			return ctrl.Result{}, err
		}
		if msg != "" {
			return r.waitForDeletion(ctx, clusterDataPlane, msg)
		}
	}

	// Notify gateway of ClusterDataPlane deletion before removing finalizer
	if r.GatewayClient != nil {
		if err := r.notifyGateway(ctx, clusterDataPlane, "deleted"); err != nil {
			if shouldRetry, result, retryErr := gatewayClient.HandleGatewayError(logger, err, "ClusterDataPlane deletion"); shouldRetry {
				return result, retryErr
			}
		}
	}

	// Invalidate cached Kubernetes client before removing finalizer
	// This ensures the cache is cleaned up even if the ClusterDataPlane CR is deleted
	if r.ClientMgr != nil && r.CacheVersion != "" {
		r.invalidateCache(ctx, clusterDataPlane)
	}

	// Remove the finalizer once cleanup is done
	if controllerutil.RemoveFinalizer(clusterDataPlane, ClusterDataPlaneCleanupFinalizer) {
		if err := r.Update(ctx, clusterDataPlane); err != nil {
			return ctrl.Result{}, fmt.Errorf("failed to remove finalizer: %w", err)
		}
	}

	logger.Info("Successfully finalized clusterdataplane")
	return ctrl.Result{}, nil
}

// waitForDeletion reports why the deletion is waiting and retries it later.
func (r *Reconciler) waitForDeletion(ctx context.Context, clusterDataPlane *openritiv1alpha1.ClusterDataPlane, msg string) (ctrl.Result, error) {
	log.FromContext(ctx).Info(msg, "clusterdataplane", clusterDataPlane.Name)
	if meta.SetStatusCondition(&clusterDataPlane.Status.Conditions, controller.NewPlaneDeletionBlockedCondition(clusterDataPlane.Generation, msg)) {
		if err := r.Status().Update(ctx, clusterDataPlane); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{RequeueAfter: controller.PlaneDeletionRetryInterval}, nil
}

// countReferencingEnvironments returns the number of environments, in any namespace, that use this clusterdataplane.
// It reads them uncached, as the cache can miss an environment that was just created.
func (r *Reconciler) countReferencingEnvironments(ctx context.Context, clusterDataPlane *openritiv1alpha1.ClusterDataPlane) (int, error) {
	reader := client.Reader(r.Client)
	if r.APIReader != nil {
		reader = r.APIReader
	}
	environments := &openritiv1alpha1.EnvironmentList{}
	if err := reader.List(ctx, environments); err != nil {
		return 0, fmt.Errorf("failed to list environments: %w", err)
	}

	count := 0
	for i := range environments.Items {
		env := &environments.Items[i]
		if ref := env.Spec.DataPlaneRef; ref != nil {
			if ref.Kind == openritiv1alpha1.DataPlaneRefKindClusterDataPlane && ref.Name == clusterDataPlane.Name {
				count++
			}
			continue
		}

		// Without a ref, an environment uses the default ClusterDataPlane unless its namespace has a default DataPlane.
		if clusterDataPlane.Name != controller.DefaultPlaneName {
			continue
		}
		plane, err := controller.GetDataPlaneFromRef(ctx, reader, env.Namespace, nil)
		if err != nil {
			return 0, fmt.Errorf("failed to resolve the default data plane of environment %s/%s: %w", env.Namespace, env.Name, err)
		}
		if plane.ClusterDataPlane != nil {
			count++
		}
	}
	return count, nil
}
