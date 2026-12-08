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
	"io"
	"net/http"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Public IPv4 discovery", Serial, func() {
	const (
		expectedIP       = "192.0.2.10"
		expectedURL      = "https://api.ipify.org"
		expectedTimeout  = 2 * time.Second
		unavailableError = "public IP discovery returned HTTP status 503"
		oversizeError    = "public IP discovery response is too large"
	)

	It("sends a GET to ipify with a deadline of at most 2s", func(ctx SpecContext) {
		stubPublicIPRequest(func(request *http.Request) (*http.Response, error) {
			Expect(request.Method).To(Equal(http.MethodGet))
			Expect(request.URL.String()).To(Equal(expectedURL))
			deadline, ok := request.Context().Deadline()
			Expect(ok).To(BeTrue())
			Expect(time.Until(deadline)).To(BeNumerically("<=", expectedTimeout))
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(expectedIP))}, nil
		})

		address, err := discoverPublicIPv4(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(address.String()).To(Equal(expectedIP))
	})

	It("cancels the ipify request when the caller cancels the lookup context", func(ctx SpecContext) {
		lookupCtx, cancel := context.WithCancel(ctx)
		DeferCleanup(cancel)
		stubPublicIPRequest(func(request *http.Request) (*http.Response, error) {
			cancel()
			Expect(request.Context().Err()).To(MatchError(context.Canceled))
			return nil, request.Context().Err()
		})

		address, err := discoverPublicIPv4(lookupCtx)
		Expect(err).To(MatchError(context.Canceled))
		Expect(address).To(BeNil())
	})

	DescribeTable("rejects an ipify response",
		func(ctx SpecContext, status int, body, expectedError string) {
			stubPublicIPRequest(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})

			address, err := discoverPublicIPv4(ctx)
			Expect(err).To(MatchError(expectedError))
			Expect(address).To(BeNil())
		},
		Entry("when HTTP 503 carries a valid IPv4 address", http.StatusServiceUnavailable, expectedIP, unavailableError),
		Entry("when the response body exceeds 64 bytes", http.StatusOK, expectedIP+strings.Repeat(" ", 64), oversizeError),
	)
})
