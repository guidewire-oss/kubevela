/*
Copyright 2026 The KubeVela Authors.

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

package credential

import (
	"os"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	"github.com/stretchr/testify/require"
)

// awsTemplate is the schema of the aws provider registration.
var awsTemplate = chartAWSProviderTemplate()

// chartAWSProviderTemplate returns the template.cue the vela-core chart renders into the
// aws provider registration, read from the chart itself so the tests judge the schema
// that ships rather than a copy of it.
func chartAWSProviderTemplate() string {
	const path = "../../../charts/vela-core/templates/cluster-core/providers/aws.yaml"
	raw, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	const start, indent = "  template.cue: |\n", "    "
	text := string(raw)
	i := strings.Index(text, start)
	if i < 0 {
		panic("no template.cue in " + path)
	}
	var out []string
	for _, line := range strings.Split(text[i+len(start):], "\n") {
		if !strings.HasPrefix(line, indent) {
			break
		}
		out = append(out, strings.TrimPrefix(line, indent))
	}
	return strings.Join(out, "\n") + "\n"
}

var _ = It("CheckProviderConfigAccepts", func() {
	t := GinkgoT()
	schemaErr, configErr := CheckProviderConfig(awsTemplate,
		[]byte(`{"clusterName":"spoke-b","region":"us-west-2","roleArn":"arn:aws:iam::222222222222:role/vela-spoke-b","externalId":"ext"}`))
	require.NoError(t, schemaErr)
	require.NoError(t, configErr)
})

var _ = It("CheckProviderConfigRejectsConfig", func() {
	t := GinkgoT()
	cases := map[string]struct {
		config  string
		wantErr string
	}{
		"missing field": {
			config:  `{"clusterName":"spoke-b","region":"us-west-2","roleArn":"arn:aws:iam::222222222222:role/vela-spoke-b"}`,
			wantErr: "externalId",
		},
		"pattern mismatch": {
			config:  `{"clusterName":"spoke-b","region":"us-west-2","roleArn":"not-an-arn","externalId":"ext"}`,
			wantErr: "roleArn",
		},
		"wrong type": {
			config:  `{"clusterName":7,"region":"us-west-2","roleArn":"arn:aws:iam::222222222222:role/r","externalId":"ext"}`,
			wantErr: "clusterName",
		},
		"unknown field": {
			config:  `{"clusterName":"spoke-b","region":"us-west-2","roleArn":"arn:aws:iam::222222222222:role/r","externalId":"ext","authMode":"irsa"}`,
			wantErr: "authMode",
		},
		"empty externalId": {
			config:  `{"clusterName":"spoke-b","region":"us-west-2","roleArn":"arn:aws:iam::222222222222:role/r","externalId":""}`,
			wantErr: "externalId",
		},
		"empty clusterName": {
			config:  `{"clusterName":"","region":"us-west-2","roleArn":"arn:aws:iam::222222222222:role/r","externalId":"ext"}`,
			wantErr: "clusterName",
		},
		"empty region": {
			config:  `{"clusterName":"spoke-b","region":"","roleArn":"arn:aws:iam::222222222222:role/r","externalId":"ext"}`,
			wantErr: "region",
		},
		"clusterName that is not an EKS name": {
			config:  `{"clusterName":"has space","region":"us-west-2","roleArn":"arn:aws:iam::222222222222:role/r","externalId":"ext"}`,
			wantErr: "clusterName",
		},
		"region that is not an AWS region": {
			config:  `{"clusterName":"spoke-b","region":"US West","roleArn":"arn:aws:iam::222222222222:role/r","externalId":"ext"}`,
			wantErr: "region",
		},
		"not json": {
			config:  `{`,
			wantErr: "not valid JSON",
		},
	}
	for name, tc := range cases {
		By(name, func() {
			schemaErr, configErr := CheckProviderConfig(awsTemplate, []byte(tc.config))
			require.NoError(t, schemaErr)
			require.Error(t, configErr)
			require.Contains(t, configErr.Error(), tc.wantErr)
		})
	}
})

var _ = It("CheckProviderConfigReportsBrokenSchemaSeparately", func() {
	t := GinkgoT()
	cases := map[string]struct {
		template string
		wantErr  string
	}{
		"does not compile": {template: `#ProviderConfig: {`, wantErr: "does not compile"},
		"no definition":    {template: `parameter: {a: string}`, wantErr: "has no #ProviderConfig definition"},
	}
	for name, tc := range cases {
		By(name, func() {
			schemaErr, configErr := CheckProviderConfig(tc.template, []byte(`{"a":"b"}`))
			require.Error(t, schemaErr)
			require.Contains(t, schemaErr.Error(), tc.wantErr)
			require.NoError(t, configErr)
		})
	}
})
