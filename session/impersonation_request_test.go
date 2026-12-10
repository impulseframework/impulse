package session

import (
	"go/types"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-playground/errors/v5"
	"golang.org/x/tools/go/packages"
)

// The programs kept for the type checker to refuse, as loadTypes is asked for them. A new
// one is added here.
var typeCheckedPrograms = []string{
	"./testdata/handbuilt",
	"../testdata/sealedstorage",
	"../testdata/sealedwrapper",
	"../testdata/sealedfromnothing",
	"../testdata/opaqueoption",
}

// typeChecked type-checks, once for the test run, the session library's packages and the
// programs kept beside them, each with everything it imports, from source. Every test that
// asks the type checker a question reads this one load: loading again for each was most
// of the package's test time.
var typeChecked = sync.OnceValues(func() ([]*packages.Package, error) {
	loaded, err := packages.Load(&packages.Config{Mode: packages.NeedName | packages.NeedTypes | packages.NeedSyntax | packages.NeedTypesInfo | packages.NeedImports | packages.NeedDeps}, append([]string{"./..."}, typeCheckedPrograms...)...)
	if err != nil {
		return nil, errors.Wrap(err, "packages.Load()")
	}

	return loaded, nil
})

// loadTypes type-checks the one package pattern names, from the session package's
// directory, and returns it with whatever errors the type checker found. The package is
// read from the shared load (typeChecked), which holds the session package and every
// program typeCheckedPrograms names.
func loadTypes(t *testing.T, pattern string) *packages.Package {
	t.Helper()

	loaded, err := typeChecked()
	if err != nil {
		t.Fatalf("packages.Load(%s) error = %v", pattern, err)
	}
	want := path.Join(reflect.TypeFor[Impersonations]().PkgPath(), pattern)
	var pkgs []*packages.Package
	for _, pkg := range loaded {
		if pkg.PkgPath == want {
			pkgs = append(pkgs, pkg)
		}
	}
	if len(pkgs) != 1 {
		t.Fatalf("packages.Load(%s) loaded %d packages, want 1", pattern, len(pkgs))
	}

	return pkgs[0]
}

// loadLibrary answers the shared load's packages other than the programs', in the load's
// order: what ./... names from the session package's directory, the session library's
// packages.
func loadLibrary(t *testing.T) []*packages.Package {
	t.Helper()

	loaded, err := typeChecked()
	if err != nil {
		t.Fatalf("packages.Load(./...) error = %v", err)
	}
	root := reflect.TypeFor[Impersonations]().PkgPath()
	programs := make(map[string]bool, len(typeCheckedPrograms))
	for _, pattern := range typeCheckedPrograms {
		programs[path.Join(root, pattern)] = true
	}
	library := make([]*packages.Package, 0, len(loaded))
	for _, pkg := range loaded {
		if !programs[pkg.PkgPath] {
			library = append(library, pkg)
		}
	}

	return library
}

// TestLoadLibrary_isEveryPackageOfThePattern holds loadLibrary to the packages ./... names:
// a load of the pattern alone, names only, gives the same packages.
func TestLoadLibrary_isEveryPackageOfThePattern(t *testing.T) {
	t.Parallel()

	named, err := packages.Load(&packages.Config{Mode: packages.NeedName}, "./...")
	if err != nil {
		t.Fatalf("packages.Load(./...) error = %v", err)
	}
	pkgPaths := func(pkgs []*packages.Package) []string {
		paths := make([]string, 0, len(pkgs))
		for _, pkg := range pkgs {
			paths = append(paths, pkg.PkgPath)
		}
		slices.Sort(paths)

		return paths
	}
	want, got := pkgPaths(named), pkgPaths(loadLibrary(t))
	if !slices.Contains(want, reflect.TypeFor[Impersonations]().PkgPath()) {
		t.Fatalf("packages.Load(./...) = %v, want the session package among them", want)
	}
	if !slices.Equal(got, want) {
		t.Errorf("loadLibrary() = %v, want the packages ./... names: %v", got, want)
	}
}

// TestImpersonationRequest_noFieldAnApplicationCanSet pins the shape that makes the
// declaration the only way to a request: the request an impersonated session starts
// from has fields, and none of them is exported, so no application names one in a
// literal or assigns to one.
func TestImpersonationRequest_noFieldAnApplicationCanSet(t *testing.T) {
	t.Parallel()

	request := reflect.TypeFor[ImpersonationRequest]()
	if request.Kind() != reflect.Struct || request.NumField() == 0 {
		t.Fatalf("ImpersonationRequest is a %s with %d fields, want a struct that carries the request", request.Kind(), request.NumField())
	}
	for i := range request.NumField() {
		if field := request.Field(i); field.IsExported() {
			t.Errorf("ImpersonationRequest.%s is exported: an application could set it and start a session no declaration allowed", field.Name)
		}
	}
}

// TestImpersonationRequest_builtByHandDoesNotCompile type-checks the handbuilt program,
// which writes a request by hand with an actor, a principal and a mask, and pins that
// the Go type checker refuses each field: a request is made by the declaration alone
// (Impersonations.Request, Impersonations.RequestFor), and a program that builds one
// itself does not compile.
func TestImpersonationRequest_builtByHandDoesNotCompile(t *testing.T) {
	t.Parallel()

	// A test runs in its package's directory, which is where the program is kept.
	program := loadTypes(t, "./testdata/handbuilt")
	messages := make([]string, 0, len(program.Errors))
	for _, e := range program.Errors {
		messages = append(messages, e.Msg)
	}
	want := []string{"Actor", "Principal", "Mask"}
	if len(messages) != len(want) {
		t.Fatalf("type errors = %q, want exactly one for each field the program sets: %v", messages, want)
	}
	for i, field := range want {
		if refusal := "unknown field " + field + " in struct literal of type"; !strings.Contains(messages[i], refusal) || !strings.Contains(messages[i], "session.ImpersonationRequest") {
			t.Errorf("type error %q, want the refusal of the field %s of session.ImpersonationRequest (%q)", messages[i], field, refusal)
		}
	}
}

// TestImpersonationRequest_readOnly pins what an application can do with a request it
// holds: read it. The request's methods are listed here, each takes nothing and answers
// a value, so none hands out the request's inside to be written to. A method added to
// the request is added to this list, by someone who has looked at what it returns.
func TestImpersonationRequest_readOnly(t *testing.T) {
	t.Parallel()

	want := []string{"Actor", "ActorRealm", "ActorSessionID", "Kind", "Mask", "MaxDuration", "Principal", "Reason"}

	request := reflect.TypeFor[*ImpersonationRequest]()
	got := make([]string, 0, request.NumMethod())
	for i := range request.NumMethod() {
		method := request.Method(i)
		got = append(got, method.Name)
		if method.Type.NumIn() != 1 || method.Type.NumOut() != 1 {
			t.Errorf("ImpersonationRequest.%s takes %d arguments and answers %d values, want a reader: nothing in, one value out", method.Name, method.Type.NumIn()-1, method.Type.NumOut())

			continue
		}
		switch out := method.Type.Out(0); out.Kind() {
		case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Chan, reflect.Func, reflect.UnsafePointer, reflect.Interface:
			t.Errorf("ImpersonationRequest.%s answers a %s (%s), through which the request could be written to: answer a value", method.Name, out.Kind(), out)
		default:
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("the exported methods of ImpersonationRequest = %v, want %v: a new one is listed here once it is known to hand out nothing that can be written to", got, want)
	}
}

// TestImpersonationRequest_onlyTheDeclarationMakesOne lists every exported function and
// method of the session package that answers a request an impersonated session starts
// from, the library's own form of it included, and pins that there are two: the
// declaration's Request and RequestFor. A third way to a request, a constructor or a
// method that answers one, fails here.
func TestImpersonationRequest_onlyTheDeclarationMakesOne(t *testing.T) {
	t.Parallel()

	session := loadTypes(t, ".")
	if len(session.Errors) != 0 {
		t.Fatalf("the session package does not type-check: %v", session.Errors)
	}
	answersARequest := func(signature *types.Signature) bool {
		for i := range signature.Results().Len() {
			if strings.Contains(types.TypeString(signature.Results().At(i).Type(), nil), "ImpersonationRequest") {
				return true
			}
		}

		return false
	}

	var makers []string
	scope := session.Types.Scope()
	for _, name := range scope.Names() {
		object := scope.Lookup(name)
		if !object.Exported() {
			continue
		}
		switch object := object.(type) {
		case *types.Func:
			if signature, ok := object.Type().(*types.Signature); ok && answersARequest(signature) {
				makers = append(makers, name)
			}
		case *types.TypeName:
			methods := types.NewMethodSet(types.NewPointer(object.Type()))
			for i := range methods.Len() {
				method := methods.At(i).Obj()
				if signature, ok := method.Type().(*types.Signature); ok && method.Exported() && answersARequest(signature) {
					makers = append(makers, name+"."+method.Name())
				}
			}
		default:
		}
	}
	slices.Sort(makers)

	if want := []string{"Impersonations.Request", "Impersonations.RequestFor"}; !slices.Equal(makers, want) {
		t.Errorf("the exported functions and methods of the session package that answer a request = %v, want %v: the declaration is the only way to one", makers, want)
	}
}
