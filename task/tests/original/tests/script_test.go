package berth_test

import (
	"strings"
	"testing"

	"berth"
)

const setup = `
# one tenant, one node
{"do":"AddTenant","args":{"Name":"acme","Limit":{"CPU":8,"Mem":8,"Pods":8}}}
{"do":"AddNamespace","args":{"Name":"web","Tenant":"acme","Quota":{"CPU":8,"Mem":8,"Pods":8}}}
{"do":"AddNode","args":{"Name":"n1","Capacity":{"CPU":4,"Mem":4}}}
`

func runScript(t *testing.T, script string) (string, error) {
	t.Helper()
	var out strings.Builder
	err := berth.RunScript(strings.NewReader(script), &out)
	return out.String(), err
}

func TestScriptPrintsOutcomes(t *testing.T) {
	out, err := runScript(t, setup+
		`{"as":"acme","do":"Submit","args":{"Namespace":"web","Name":"a","Spec":{"Containers":[{"CPU":1,"Mem":1}]}}}
{"as":"acme","do":"GetUsage","args":{"Namespace":"web"}}
`)
	want := "ok\nok\nok\nok\n" +
		`{"Namespace":{"CPU":1,"Mem":1,"Pods":1},"Tenant":{"CPU":1,"Mem":1,"Pods":1},"Shared":{"CPU":1,"Mem":1}}` + "\n"
	if err != nil || out != want {
		t.Fatalf("err %v, output:\n%s", err, out)
	}
}

func TestScriptGoesOnAfterAFailedCall(t *testing.T) {
	out, err := runScript(t, `{"do":"RemoveNode","args":{"Name":"n1"}}
{"do":"ListNodes"}`)
	if err != nil || out != "error: not found\n[]\n" {
		t.Fatalf("err %v, output:\n%s", err, out)
	}
}

func TestScriptStopsAtABadLine(t *testing.T) {
	for _, bad := range []string{
		`{"do":"ListNodes"`,
		`{"do":"Reboot"}`,
		`{"do":"ListNodes","when":"now"}`,
		`{"do":"RemoveNode","args":{"Nmae":"n1"}}`,
	} {
		out, err := runScript(t, "{\"do\":\"ListNodes\"}\n\n"+bad+"\n{\"do\":\"ListNodes\"}\n")
		if err == nil || !strings.Contains(err.Error(), "line 3") || out != "[]\n" {
			t.Errorf("%s: err %v, output %q", bad, err, out)
		}
	}
}
