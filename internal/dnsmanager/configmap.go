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

package dnsmanager

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	ddkubev1alpha1 "github.com/ddflare/ddkube/api/v1alpha1"
)

const (
	configMapAddressKey = "address"
	configMapFQDNKey    = "fqdn"
)

type configMapDNSManager struct {
	// The manager uses the reconcile context for its Kubernetes calls.
	ctx context.Context
	// reader reads the record directly from the API server. A cached client
	// would start an informer over every ConfigMap in the cluster.
	reader       client.Reader
	client       client.Client
	registration *ddkubev1alpha1.DNSRegistration
}

// NewConfigMap returns a manager for the registration's simulated DNS record.
// It reads the record through reader and writes it through kubeClient.
func NewConfigMap(
	ctx context.Context,
	reader client.Reader,
	kubeClient client.Client,
	registration *ddkubev1alpha1.DNSRegistration,
) Manager {
	return &configMapDNSManager{
		ctx:          ctx,
		reader:       reader,
		client:       kubeClient,
		registration: registration,
	}
}

func (m *configMapDNSManager) Resolve(_ string) (string, error) {
	record, err := m.getOwnedConfigMap()
	if apierrors.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return record.Data[configMapAddressKey], nil
}

func (m *configMapDNSManager) Update(fqdn, address string) error {
	record, err := m.getOwnedConfigMap()
	create := apierrors.IsNotFound(err)
	switch {
	case create:
		record = &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      m.registration.Name,
				Namespace: m.registration.Namespace,
			},
		}
		if err := controllerutil.SetControllerReference(m.registration, record, m.client.Scheme()); err != nil {
			return err
		}
	case err != nil:
		return err
	case record.Data[configMapAddressKey] == address && record.Data[configMapFQDNKey] == fqdn:
		return nil
	}

	if record.Data == nil {
		record.Data = make(map[string]string)
	}
	record.Data[configMapAddressKey] = address
	record.Data[configMapFQDNKey] = fqdn

	if create {
		return m.client.Create(m.ctx, record)
	}
	return m.client.Update(m.ctx, record)
}

func (m *configMapDNSManager) getOwnedConfigMap() (*corev1.ConfigMap, error) {
	key := client.ObjectKeyFromObject(m.registration)
	record := &corev1.ConfigMap{}
	if err := m.reader.Get(m.ctx, key, record); err != nil {
		return nil, err
	}
	if !metav1.IsControlledBy(record, m.registration) {
		return nil, fmt.Errorf("ConfigMap %s is not controlled by this DNSRegistration", key)
	}
	return record, nil
}
