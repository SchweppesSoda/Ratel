package skillmgr

import (
	"reflect"
	"testing"
)

func TestPythonImportContext(t *testing.T) {
	code := `import os, plain.part as p
from extern.extra import (
    alpha as y,
    beta,
)
from .helpers import inside
if TYPE_CHECKING:
    import checked
    try:
        import soft
    except (OSError, ValueError):
        from secondary import thing
    else:
        from other import fallback
    finally:
        import opportunistic
class M:
    def method(self): import lazy
try: import star_required
except* Exception:
    import also_required
async def f():
    if True:
        import again; import grouped
import again
fake = "import untrue"
another = """import nonexistent
from ignored import nope"""
literal = f"""import ignored {dict(key="import abc")}"""
`
	got, ok := importedModules(code)
	want := map[string]string{"os": "error", "plain": "error", "extern": "error", "checked": "error", "soft": "warning", "secondary": "warning", "other": "warning", "opportunistic": "warning", "lazy": "warning", "star_required": "error", "also_required": "error", "again": "error", "grouped": "warning"}
	if !ok || !reflect.DeepEqual(want, got) {
		t.Fatalf("want %v, got %v", want, got)
	}
}
func TestPythonImportContinuations(t *testing.T) {
	src := "import alpha, \\\n    beta.package\nif True: import direct; from another import item\n# from nope import q\n"
	got, ok := importedModules(src)
	if !ok || len(got) != 4 || got["beta"] != "error" || got["another"] != "error" {
		t.Fatal(got, ok)
	}
	for _, bad := range []string{"import from\n", "from pkg import (a,\n", "import x..y\n", "from one import\n", "'''unfinished"} {
		if _, ok := importedModules(bad); ok {
			t.Errorf("accepted incomplete import %q", bad)
		}
	}
}
