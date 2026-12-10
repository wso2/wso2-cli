// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package main

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/wso2/wso2-cli/modules/intg/internal/platform"
)

// listingPageSize is how many items one listing call asks for. The core
// platform listing in internal/app/project.go asks for the same.
const listingPageSize = 100

// listingPageLimit stops a service whose cursor never ends from paging
// forever, the way internal/app/project.go's projectPageLimit does.
const listingPageLimit = 100

// readPages reads every page of a listing, in the API's order.
//
// A listing is read with limit, and with the cursor the previous page named,
// so an organization with more projects than fit one page still sees all of
// them (#347). An answer that names no next cursor ends the walk, which is
// what a listing that fits one page answers, so nothing changes for a service
// that pages nothing.
func readPages[T any](ctx context.Context, client platform.Client, path string) ([]T, error) {
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	var all []T
	cursor := ""
	for range listingPageLimit {
		query := url.Values{"limit": {strconv.Itoa(listingPageSize)}}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		var answer struct {
			Items      []T `json:"items"`
			Pagination struct {
				NextCursor string `json:"nextCursor"`
			} `json:"pagination"`
		}
		if err := client.Get(ctx, path+separator+query.Encode(), &answer); err != nil {
			return nil, err
		}
		all = append(all, answer.Items...)
		next := answer.Pagination.NextCursor
		// A service that answers the same cursor again would be read forever.
		if next == "" || next == cursor {
			return all, nil
		}
		cursor = next
	}
	return nil, fmt.Errorf("the API kept answering %s with another page", path)
}
