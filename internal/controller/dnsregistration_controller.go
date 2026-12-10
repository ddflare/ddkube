/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	netutils "k8s.io/utils/net"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	ddkubev1alpha1 "github.com/ddflare/ddkube/api/v1alpha1"
	"github.com/ddflare/ddkube/internal/dnsmanager"
)

const (
	firstVerificationDelay = time.Minute
	pendingPollInterval    = time.Minute
	defaultPollInterval    = 5 * time.Minute
)

// DNSRegistrationReconciler reconciles a DNSRegistration object
type DNSRegistrationReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	// APIReader reads credentials Secrets and ConfigMap records without the
	// manager cache, so the controller does not cache them cluster-wide.
	APIReader client.Reader
}

type providerConfigurationError string

func (e providerConfigurationError) Error() string { return string(e) }

// +kubebuilder:rbac:groups=ddkube.ddflare.org,resources=dnsregistrations,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=ddkube.ddflare.org,resources=dnsregistrations/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=ddkube.ddflare.org,resources=dnsregistrations/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get;create;update
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get

// Reconcile observes and updates the DNS record for a registration.
func (r *DNSRegistrationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	registration := &ddkubev1alpha1.DNSRegistration{}
	if err := r.Get(ctx, req.NamespacedName, registration); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !registration.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	manager, err := r.managerForRegistration(ctx, registration)
	if configErr, ok := errors.AsType[providerConfigurationError](err); ok {
		ready := metav1.Condition{
			Type:               ddkubev1alpha1.DNSRegistrationConditionReady,
			ObservedGeneration: registration.Generation,
			Status:             metav1.ConditionFalse,
			Reason:             ddkubev1alpha1.DNSRegistrationReasonProviderConfigurationError,
			Message:            configErr.Error(),
		}
		return r.saveStatus(ctx, registration, ready, nil, registration.Status.PendingUpdate, registration.Status.UpdateCooldownUntil)
	}
	if err != nil {
		return ctrl.Result{}, err
	}

	// status.pendingUpdate is a DNS provider update reservation that acts as
	// a lock: a record gets at most one provider update per
	// spec.updateCooldown (at least 5m, the default). Dynamic DNS providers
	// require clients not to update too often, and may block the hostname
	// for update "abuse".
	// reserveAndUpdate saves pendingUpdate and updateCooldownUntil in one
	// status update before it calls the provider.
	// A reconcile whose status update conflicts stops before the call, and
	// later reconciles, even after a restart, find the reservation instead of
	// updating again.
	//
	// The state machine:
	//
	//	no pending update --lookup differs, cooldown ended--> reserve, then update
	//	pending update --lookup returns the updated address--> cleared
	//	pending update --cooldown ended, lookup still differs--> new reservation
	//	pending update --otherwise--> kept, Ready=False (UpdatePending)
	//
	// A cleared reservation compares the lookup with the desired address
	// again. updateCooldownUntil outlives it, so a record that drifts right
	// after an update still waits for the cooldown.
	if pending := registration.Status.PendingUpdate; pending != nil {
		return r.reconcilePendingUpdate(ctx, registration, manager, pending)
	}
	return r.reconcileAddress(ctx, registration, manager)
}

func (r *DNSRegistrationReconciler) reconcileAddress(
	ctx context.Context,
	registration *ddkubev1alpha1.DNSRegistration,
	manager dnsmanager.Manager,
) (ctrl.Result, error) {
	observedIPv4, lookupErr := resolveObservedIPv4(manager, registration.Spec.FQDN)
	if lookupErr != nil {
		return r.saveLookupFailure(ctx, registration, lookupErr)
	}
	return r.reconcileObservedAddress(ctx, registration, manager, observedIPv4)
}

func (r *DNSRegistrationReconciler) reconcilePendingUpdate(
	ctx context.Context,
	registration *ddkubev1alpha1.DNSRegistration,
	manager dnsmanager.Manager,
	pending *ddkubev1alpha1.PendingUpdate,
) (ctrl.Result, error) {
	if delay := time.Until(pending.AttemptedAt.Add(firstVerificationDelay)); delay > 0 {
		return ctrl.Result{RequeueAfter: delay}, nil
	}

	observedIPv4, lookupErr := resolveObservedIPv4(manager, registration.Spec.FQDN)
	if lookupErr != nil {
		return r.saveLookupFailure(ctx, registration, lookupErr)
	}
	cooldownUntil := registration.Status.UpdateCooldownUntil
	if cooldownUntil == nil || !time.Now().Before(cooldownUntil.Time) || observedIPv4.Equal(parseIPv4(pending.Address)) {
		return r.reconcileObservedAddress(ctx, registration, manager, observedIPv4)
	}

	ready := metav1.Condition{
		Type:               ddkubev1alpha1.DNSRegistrationConditionReady,
		ObservedGeneration: registration.Generation,
		Status:             metav1.ConditionFalse,
		Reason:             "UpdatePending",
		Message:            "Waiting for a lookup to confirm the attempted IPv4 address",
	}
	return r.saveStatus(ctx, registration, ready, observedIPv4, pending, cooldownUntil)
}

func (r *DNSRegistrationReconciler) reconcileObservedAddress(
	ctx context.Context,
	registration *ddkubev1alpha1.DNSRegistration,
	manager dnsmanager.Manager,
	observedIPv4 net.IP,
) (ctrl.Result, error) {
	cooldownUntil := registration.Status.UpdateCooldownUntil
	desiredIPv4, err := selectDesiredIPv4(ctx, registration.Spec.Address)
	if err != nil {
		log.FromContext(ctx).Error(err, "Could not discover public IPv4 address")
		pending := registration.Status.PendingUpdate
		if pending != nil && observedIPv4 != nil && observedIPv4.Equal(parseIPv4(pending.Address)) {
			pending = nil
		}
		ready := metav1.Condition{
			Type:               ddkubev1alpha1.DNSRegistrationConditionReady,
			ObservedGeneration: registration.Generation,
			Status:             metav1.ConditionUnknown,
			Reason:             "AddressDiscoveryFailed",
			Message:            "Could not discover the controller's public IPv4 address",
		}
		return r.saveStatus(ctx, registration, ready, observedIPv4, pending, cooldownUntil)
	}
	if observedIPv4 != nil && observedIPv4.Equal(desiredIPv4) {
		ready := metav1.Condition{
			Type:               ddkubev1alpha1.DNSRegistrationConditionReady,
			ObservedGeneration: registration.Generation,
			Status:             metav1.ConditionTrue,
			Reason:             "AddressMatches",
			Message:            "Resolved address matches the desired IPv4 address",
		}
		return r.saveStatus(ctx, registration, ready, observedIPv4, nil, cooldownUntil)
	}

	ready := metav1.Condition{
		Type:               ddkubev1alpha1.DNSRegistrationConditionReady,
		ObservedGeneration: registration.Generation,
		Status:             metav1.ConditionFalse,
		Reason:             "AddressMismatch",
		Message:            "Resolved address does not match the desired IPv4 address",
	}
	if desiredIPv4 == nil {
		return r.saveStatus(ctx, registration, ready, observedIPv4, nil, cooldownUntil)
	}
	if cooldownUntil != nil && time.Now().Before(cooldownUntil.Time) {
		result, err := r.saveStatus(ctx, registration, ready, observedIPv4, nil, cooldownUntil)
		if err == nil && result.RequeueAfter == 0 {
			result.RequeueAfter = max(time.Until(cooldownUntil.Time), time.Nanosecond)
		}
		return result, err
	}
	return r.reserveAndUpdate(ctx, registration, manager, ready, observedIPv4, desiredIPv4.String())
}

func (r *DNSRegistrationReconciler) managerForRegistration(
	ctx context.Context,
	registration *ddkubev1alpha1.DNSRegistration,
) (dnsmanager.Manager, error) {
	provider := registration.Spec.Provider

	if !isProviderTypeValid(provider) {
		return nil, providerConfigurationError("Select a supported spec.provider.type")
	}
	if provider.Type == ddkubev1alpha1.DNSProviderConfigMap {
		return dnsmanager.NewConfigMap(ctx, r.APIReader, r.Client, registration), nil
	}

	if provider.Endpoint != nil {
		return nil, providerConfigurationError("Create a DNSRegistration without spec.provider.endpoint to use the provider's built-in endpoint")
	}

	if provider.CredentialsSecretRef == nil || provider.CredentialsSecretRef.Name == "" {
		return nil, providerConfigurationError("Set spec.provider.credentialsSecretRef.name to a Secret in this namespace")
	}

	key := client.ObjectKey{Namespace: registration.Namespace, Name: provider.CredentialsSecretRef.Name}
	secret := &corev1.Secret{}
	if err := r.APIReader.Get(ctx, key, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, providerConfigurationError(fmt.Sprintf("Create the referenced credentials Secret %s", key))
		}
		if apierrors.IsForbidden(err) {
			return nil, providerConfigurationError(fmt.Sprintf("Grant the controller read access to credentials Secret %s", key))
		}
		return nil, fmt.Errorf("could not read credentials Secret %s: %w", key, err)
	}
	token := string(secret.Data["token"])
	if token == "" {
		return nil, providerConfigurationError(fmt.Sprintf("Set a non-empty token key in credentials Secret %s", key))
	}
	manager, err := dnsmanager.NewDDNS(provider.Type, token)
	if err != nil {
		return nil, providerConfigurationError(fmt.Sprintf("Check the %s settings and credentials in Secret %s", provider.Type, key))
	}
	return manager, nil
}

func isProviderTypeValid(provider ddkubev1alpha1.DNSProvider) bool {
	switch provider.Type {
	case ddkubev1alpha1.DNSProviderCloudflare,
		ddkubev1alpha1.DNSProviderDyn,
		ddkubev1alpha1.DNSProviderNoIP,
		ddkubev1alpha1.DNSProviderConfigMap:
		return true
	default:
		return false
	}
}

// resolveObservedIPv4 delegates the lookup to the manager and normalizes its result.
func resolveObservedIPv4(manager dnsmanager.Manager, fqdn string) (net.IP, error) {
	observed, err := manager.Resolve(fqdn)
	if err != nil {
		return nil, err
	}
	return parseIPv4(observed), nil
}

func parseIPv4(address string) net.IP {
	// The CRD accepts IPv4 addresses with leading zeros (192.000.002.010)
	// and IPv4-mapped addresses (::ffff:192.0.2.10). Both represent 192.0.2.10.
	return netutils.ParseIPSloppy(address).To4()
}

func selectDesiredIPv4(ctx context.Context, staticAddress string) (net.IP, error) {
	if staticAddress != "" {
		return parseIPv4(staticAddress), nil
	}
	return discoverPublicIPv4(ctx)
}

func (r *DNSRegistrationReconciler) saveLookupFailure(
	ctx context.Context,
	registration *ddkubev1alpha1.DNSRegistration,
	lookupErr error,
) (ctrl.Result, error) {
	ready := metav1.Condition{
		Type:               ddkubev1alpha1.DNSRegistrationConditionReady,
		ObservedGeneration: registration.Generation,
		Status:             metav1.ConditionUnknown,
		Reason:             "LookupFailed",
		Message:            fmt.Sprintf("Could not resolve the DNS record: %v", lookupErr),
	}
	result, err := r.saveStatus(ctx, registration, ready, nil, registration.Status.PendingUpdate, registration.Status.UpdateCooldownUntil)
	if err == nil && result.RequeueAfter == 0 {
		result.RequeueAfter = defaultPollInterval
	}
	return result, err
}

func (r *DNSRegistrationReconciler) reserveAndUpdate(
	ctx context.Context,
	registration *ddkubev1alpha1.DNSRegistration,
	manager dnsmanager.Manager,
	ready metav1.Condition,
	observedIPv4 net.IP,
	desiredAddress string,
) (ctrl.Result, error) {
	cooldown := registration.Spec.UpdateCooldown
	if cooldown == nil {
		return ctrl.Result{}, errors.New("spec.updateCooldown is missing")
	}
	pending := &ddkubev1alpha1.PendingUpdate{
		Address:     desiredAddress,
		AttemptedAt: metav1.NewTime(time.Now().Truncate(time.Second)),
	}
	deadline := pending.AttemptedAt.Add(cooldown.Duration).Truncate(time.Second)
	cooldownUntil := metav1.NewTime(deadline)
	if _, err := r.saveStatus(ctx, registration, ready, observedIPv4, pending, &cooldownUntil); err != nil {
		return ctrl.Result{}, err
	}

	logger := log.FromContext(ctx).WithValues("fqdn", registration.Spec.FQDN, "address", pending.Address)
	logger.Info("Updating DNS record", "provider", registration.Spec.Provider.Type)
	if err := manager.Update(registration.Spec.FQDN, pending.Address); err != nil {
		// Provider error text can contain credentials.
		logger.Error(nil, "Could not update DNS record", "errorType", fmt.Sprintf("%T", err))
		ready.Reason = "UpdateFailed"
		ready.Message = "Could not update the DNS record"
		failedUpdate := pending.DeepCopy()
		failedUpdate.ErrorMessage = ready.Message
		if _, statusErr := r.saveStatus(ctx, registration, ready, observedIPv4, failedUpdate, &cooldownUntil); statusErr != nil {
			return ctrl.Result{}, statusErr
		}
	} else {
		logger.Info("DNS record updated successfully")
	}

	delay := time.Until(pending.AttemptedAt.Add(firstVerificationDelay))
	return ctrl.Result{RequeueAfter: max(delay, time.Nanosecond)}, nil
}

func (r *DNSRegistrationReconciler) saveStatus(
	ctx context.Context,
	registration *ddkubev1alpha1.DNSRegistration,
	ready metav1.Condition,
	observedIPv4 net.IP,
	pending *ddkubev1alpha1.PendingUpdate,
	cooldownUntil *metav1.Time,
) (ctrl.Result, error) {
	status := &registration.Status
	readyChanged := meta.SetStatusCondition(&status.Conditions, ready)
	statusChanged := readyChanged
	if observedIPv4 != nil {
		canonicalAddress := observedIPv4.String()
		if status.LastResolvedAddress != canonicalAddress {
			status.LastResolvedAddress = canonicalAddress
			statusChanged = true
		}
	}
	if status.PendingUpdate != pending {
		status.PendingUpdate = pending
		statusChanged = true
	}
	if !status.UpdateCooldownUntil.Equal(cooldownUntil) {
		status.UpdateCooldownUntil = cooldownUntil
		statusChanged = true
	}

	if statusChanged {
		// Strict validation rejects reservations when the installed CRD lacks the reservation fields.
		if err := r.Status().Update(ctx, registration, client.FieldValidation(metav1.FieldValidationStrict)); err != nil {
			return ctrl.Result{}, err
		}
		if readyChanged {
			log.FromContext(ctx).Info("Changed DNSRegistration readiness",
				"status", ready.Status, "reason", ready.Reason, "message", ready.Message)
		}
	}

	result := ctrl.Result{}
	if interval := registration.Spec.PollInterval; interval != nil {
		result.RequeueAfter = interval.Duration
	} else if registration.Spec.Address == "" {
		result.RequeueAfter = defaultPollInterval
	} else if pending != nil {
		result.RequeueAfter = pendingPollInterval
	}
	return result, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *DNSRegistrationReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.APIReader = mgr.GetAPIReader()
	registrationChanges := predicate.Or(
		predicate.GenerationChangedPredicate{},
		predicate.AnnotationChangedPredicate{},
		predicate.LabelChangedPredicate{},
	)
	return ctrl.NewControllerManagedBy(mgr).
		For(&ddkubev1alpha1.DNSRegistration{}, builder.WithPredicates(registrationChanges)).
		Named("dnsregistration").
		Complete(r)
}
