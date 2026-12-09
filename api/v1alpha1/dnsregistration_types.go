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

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// EDIT THIS FILE!  THIS IS SCAFFOLDING FOR YOU TO OWN!
// NOTE: json tags are required.  Any new fields you add must have json tags for the fields to be serialized.

// DNSRegistrationSpec defines the desired state of DNSRegistration
type DNSRegistrationSpec struct {
	// FQDN is the immutable hostname whose address the registration maintains.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="fqdn is immutable"
	FQDN string `json:"fqdn"`

	// Address is a static IPv4 address. Omit it to use the controller's public IPv4.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:Format=ipv4
	Address string `json:"address,omitempty"`

	// Provider selects the backend for the registration.
	// +required
	Provider DNSProvider `json:"provider"`

	// PollInterval sets the interval between regular checks and must be at least one minute.
	// Dynamic registrations use 5 minutes by default. Static registrations set this field to opt in to regular checks.
	// +optional
	// +kubebuilder:validation:XValidation:rule="duration(self) >= duration('1m')",message="pollInterval must be at least 1m"
	PollInterval *metav1.Duration `json:"pollInterval,omitempty"`

	// UpdateCooldown sets the minimum time between attempts to update the FQDN's DNS record.
	// The cooldown starts when the controller reserves an attempt, even if the update fails or is interrupted.
	// It defaults to five minutes and must be at least five minutes.
	// +optional
	// +kubebuilder:default="5m"
	// +kubebuilder:validation:XValidation:rule="duration(self) >= duration('5m')",message="updateCooldown must be at least 5m"
	UpdateCooldown *metav1.Duration `json:"updateCooldown,omitempty"`
}

// DNSProviderType identifies the backend that maintains a registration.
type DNSProviderType string

const (
	DNSProviderConfigMap  DNSProviderType = "ConfigMap"
	DNSProviderCloudflare DNSProviderType = "Cloudflare"
	DNSProviderDyn        DNSProviderType = "Dyn"
	DNSProviderNoIP       DNSProviderType = "NoIP"
)

// DNSProvider selects where the address is maintained and how to connect.
// +kubebuilder:validation:XValidation:rule="self.type == 'ConfigMap' || has(self.credentialsSecretRef)",fieldPath=".credentialsSecretRef",message="credentialsSecretRef is required for DDNS providers"
// +kubebuilder:validation:XValidation:rule="has(self.endpoint) == has(oldSelf.endpoint) && (!has(self.endpoint) || self.endpoint == oldSelf.endpoint)",fieldPath=".endpoint",message="provider endpoint is immutable"
type DNSProvider struct {
	// Type selects the ConfigMap simulator or a DDNS provider. It is immutable.
	// +required
	// +kubebuilder:validation:Enum=ConfigMap;Cloudflare;Dyn;NoIP
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="provider type is immutable"
	Type DNSProviderType `json:"type"`

	// CredentialsSecretRef names the provider credentials Secret in the registration's namespace.
	// DDNS providers require this reference.
	// +optional
	CredentialsSecretRef *CredentialsSecretReference `json:"credentialsSecretRef,omitempty"`

	// Endpoint is immutable. Omit it for DDNS providers, which use their built-in
	// endpoints. ConfigMap ignores this field.
	// +optional
	Endpoint *string `json:"endpoint,omitempty"`
}

// CredentialsSecretReference identifies a Secret in the registration's namespace.
type CredentialsSecretReference struct {
	// Name is the name of the credentials Secret.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:XValidation:rule="!format.dns1123Subdomain().validate(self).hasValue()",message="must be a DNS subdomain name such as ddns-credentials"
	Name string `json:"name"`
}

// DNSRegistrationConditionReady reports whether a DNS lookup confirmed the desired address.
const DNSRegistrationConditionReady = "Ready"

// DNSRegistrationReasonProviderConfigurationError indicates that the provider configuration requires correction.
const DNSRegistrationReasonProviderConfigurationError = "ProviderConfigurationError"

// DNSRegistrationStatus defines the observed state of DNSRegistration.
type DNSRegistrationStatus struct {
	// LastResolvedAddress is the most recent IPv4 address observed for the registration.
	// +optional
	// +kubebuilder:validation:Format=ipv4
	LastResolvedAddress string `json:"lastResolvedAddress,omitempty"`

	// PendingUpdate is a reserved write awaiting verification by a lookup.
	// +optional
	PendingUpdate *PendingUpdate `json:"pendingUpdate,omitempty"`

	// UpdateCooldownUntil is the earliest time the controller can reserve another write.
	// +optional
	UpdateCooldownUntil *metav1.Time `json:"updateCooldownUntil,omitempty"`

	// Conditions represent the current state of the DNSRegistration.
	// Ready reports whether the desired address has been confirmed by a lookup.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// PendingUpdate records the address and time of a reserved DNS write.
type PendingUpdate struct {
	// Address is the IPv4 address reserved for the write.
	// +required
	// +kubebuilder:validation:Format=ipv4
	Address string `json:"address"`

	// AttemptedAt is when the controller reserved the write.
	// +required
	AttemptedAt metav1.Time `json:"attemptedAt"`

	// ErrorMessage describes a provider write error that occurred during this attempt.
	// +optional
	ErrorMessage string `json:"errorMessage,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="FQDN",type=string,JSONPath=".spec.fqdn"
// +kubebuilder:printcolumn:name="Provider",type=string,JSONPath=".spec.provider.type",priority=1
// +kubebuilder:printcolumn:name="Desired",type=string,JSONPath=".spec.address"
// +kubebuilder:printcolumn:name="Resolved",type=string,JSONPath=".status.lastResolvedAddress"
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Reason",type=string,JSONPath=".status.conditions[?(@.type==\"Ready\")].reason",priority=1
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=".metadata.creationTimestamp"

// DNSRegistration is the Schema for the dnsregistrations API
type DNSRegistration struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of DNSRegistration
	// +required
	Spec DNSRegistrationSpec `json:"spec"`

	// status defines the observed state of DNSRegistration
	// +optional
	Status DNSRegistrationStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// DNSRegistrationList contains a list of DNSRegistration
type DNSRegistrationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []DNSRegistration `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &DNSRegistration{}, &DNSRegistrationList{})
		return nil
	})
}
