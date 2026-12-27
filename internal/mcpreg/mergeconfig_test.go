package mcpreg

import (
	"strings"
	"testing"
)

func TestMergeConfigRefusesWhatIsNotAnObject(t *testing.T) {
	for _, theirs := range []string{`{"model": `, `["a"]`, `null`, `model=big`, `{} /* never closed`} {
		env := map[string]string{"ACME_CONFIG": theirs}
		err := MergeConfig(env, "ACME_CONFIG", []byte(`{"model":"big"}`))
		if err == nil || !strings.HasPrefix(err.Error(), "ACME_CONFIG is not a JSON object: ") || env["ACME_CONFIG"] != theirs {
			t.Errorf("%s: err = %v, value %q; want a refusal that names the variable", theirs, err, env["ACME_CONFIG"])
		}
	}
}
