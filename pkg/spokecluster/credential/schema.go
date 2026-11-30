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
	"fmt"
	"strings"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	cueerrors "cuelang.org/go/cue/errors"
	cuejson "cuelang.org/go/encoding/json"
)

// CheckProviderConfig unifies a provider config with the #ProviderConfig
// definition of a registration's CUE template.
//
// It reports two different failures separately, because they have different
// owners. schemaErr means the template itself is unusable (it does not compile,
// or has no #ProviderConfig): that is the provider installer's problem and says
// nothing about the config. configErr means the config does not fit the schema:
// that is the SpokeCluster author's problem. Both are nil when the config fits.
//
// A definition is closed in CUE, so a field the schema does not name is an
// error rather than passed through.
func CheckProviderConfig(template string, config []byte) (schemaErr, configErr error) {
	cueCtx := cuecontext.New()
	tpl := cueCtx.CompileString(template, cue.Filename(RegistrationKeyTemplate))
	if err := tpl.Err(); err != nil {
		return fmt.Errorf("%s does not compile: %s", RegistrationKeyTemplate, cueErrorText(err)), nil
	}
	schema := tpl.LookupPath(cue.ParsePath(RegistrationSchemaPath))
	if !schema.Exists() {
		return fmt.Errorf("%s has no %s definition", RegistrationKeyTemplate, RegistrationSchemaPath), nil
	}
	if err := schema.Err(); err != nil {
		return fmt.Errorf("%s in %s is invalid: %s", RegistrationSchemaPath, RegistrationKeyTemplate, cueErrorText(err)), nil
	}

	expr, err := cuejson.Extract("config", config)
	if err != nil {
		return nil, fmt.Errorf("config is not valid JSON: %s", cueErrorText(err))
	}
	value := cueCtx.BuildExpr(expr)
	if err := value.Err(); err != nil {
		return nil, fmt.Errorf("config is not valid: %s", cueErrorText(err))
	}
	if err := schema.Unify(value).Validate(cue.Concrete(true)); err != nil {
		return nil, fmt.Errorf("%s", cueErrorText(err))
	}
	return nil, nil
}

// cueErrorText flattens a CUE error list into one line. The positions are
// dropped: they point into a template and a config the reader cannot open.
func cueErrorText(err error) string {
	var msgs []string
	for _, e := range cueerrors.Errors(err) {
		format, args := e.Msg()
		msg := fmt.Sprintf(format, args...)
		if path := strings.Join(e.Path(), "."); path != "" && !strings.Contains(msg, path) {
			msg = path + ": " + msg
		}
		msgs = append(msgs, msg)
	}
	if len(msgs) == 0 {
		return err.Error()
	}
	return strings.Join(msgs, "; ")
}
