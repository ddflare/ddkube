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
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	publicIPv4URL              = "https://api.ipify.org"
	publicIPv4Timeout          = 2 * time.Second
	maxPublicIPv4ResponseBytes = 64
)

func discoverPublicIPv4(ctx context.Context) (net.IP, error) {
	ctx, cancel := context.WithTimeout(ctx, publicIPv4Timeout)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, publicIPv4URL, nil)
	if err != nil {
		return nil, err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("public IP discovery returned HTTP status %d", response.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, maxPublicIPv4ResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxPublicIPv4ResponseBytes {
		return nil, errors.New("public IP discovery response is too large")
	}
	if address := parseIPv4(strings.TrimSpace(string(body))); address != nil {
		return address, nil
	}
	return nil, errors.New("public IP discovery returned an invalid IPv4 address")
}
