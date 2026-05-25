# Version Mismatches While Using Harvester Generated Clientset

This project imports Harvester's generated clientset from:

```go
github.com/harvester/harvester/pkg/generated/clientset/versioned
```

The clientset compiles inside the Harvester repo because Harvester's own
`go.mod` has several `replace` directives. Those replacements are not inherited
by downstream modules. When this learning project imports Harvester as a normal
dependency, Go resolves dependencies from this project's `go.mod`, so we must
carry the important replacements here too.

## What Happened

### 1. Invalid `k8s.io/kube-openapi` revision

`go mod tidy` first failed with:

```text
k8s.io/kube-openapi@v0.32.8: unknown revision v0.32.8
```

Harvester depends on a module graph that mentions `k8s.io/kube-openapi v0.32.8`,
but that is not a valid module tag. Harvester handles this with a `replace`
directive to a pseudo-version.

### 2. Kubernetes client version drift

The next failure showed packages missing from the selected Kubernetes modules:

```text
k8s.io/client-go/gentype: package provided by k8s.io/client-go at latest version v0.36.1 but not at required version v12.0.0+incompatible
```

There were also missing old API packages such as:

```text
k8s.io/api/autoscaling/v2beta1
k8s.io/api/batch/v2alpha1
k8s.io/api/settings/v1alpha1
```

This happened because the dependency graph tried to mix very old Kubernetes
module paths, Harvester's generated clients, and newer Kubernetes versions.
Generated Kubernetes clients are tightly coupled to the Kubernetes library
versions used when they were generated.

### 3. Rancher split module revision

`go mod tidy` also failed with:

```text
github.com/rancher/rancher/pkg/apis@v0.0.0: unknown revision pkg/apis/v0.0.0
```

Harvester imports Rancher API packages from the split module
`github.com/rancher/rancher/pkg/apis`. Harvester's own `go.mod` replaces that
placeholder version with a real pseudo-version, so this project needs the same
kind of replacement.

### 4. YAML module path mismatch

One compile attempt failed with:

```text
cannot use *go.yaml.in/yaml/v3.Node as *gopkg.in/yaml.v3.Node
```

This came from combining a newer `gnostic-models` dependency with an older
`kube-openapi` dependency. The types look similar, but Go treats different
module import paths as different types.

### 5. `structured-merge-diff` version mismatch

Trying a newer `kube-openapi` pseudo-version fixed the YAML error but introduced:

```text
cannot use []sigs.k8s.io/structured-merge-diff/v6/schema.TypeDef
as []sigs.k8s.io/structured-merge-diff/v4/schema.TypeDef
```

That meant the newer `kube-openapi` dependency expected
`structured-merge-diff/v6`, while the Kubernetes version used by Harvester's
clientset expected `structured-merge-diff/v4`.

### 6. `controller-runtime` too new for Kubernetes `v0.33.7`

After aligning Kubernetes modules to `v0.33.7`, compile failed with:

```text
undefined: runtime.ApplyConfiguration
```

The selected `sigs.k8s.io/controller-runtime v0.23.3` expected newer Kubernetes
runtime APIs than `k8s.io/apimachinery v0.33.7` provides. Harvester's own module
uses `controller-runtime v0.21.0`, which matches that Kubernetes generation.

## Current Fix In This Project

The important replacements currently carried in this project's `go.mod` are:

```go
replace (
	github.com/google/gnostic-models => github.com/google/gnostic-models v0.6.9
	github.com/rancher/rancher/pkg/apis => github.com/rancher/rancher/pkg/apis v0.0.0-20250828140533-07a90f09a491
	k8s.io/api => k8s.io/api v0.33.7
	k8s.io/apimachinery => k8s.io/apimachinery v0.33.7
	k8s.io/client-go => k8s.io/client-go v0.33.7
	k8s.io/kube-openapi v0.32.8 => k8s.io/kube-openapi v0.0.0-20250318190949-c8a335a9a2ff
	sigs.k8s.io/controller-runtime => sigs.k8s.io/controller-runtime v0.21.0
)
```

These replacements align this learning project with the versions Harvester uses
to build its generated clientset.

## Lesson Learned

When importing a generated Kubernetes clientset from another large project:

- Check that project's `go.mod`, especially its `replace` block.
- Downstream modules do not inherit dependency replacements.
- Keep `k8s.io/api`, `k8s.io/apimachinery`, and `k8s.io/client-go` on the same
  Kubernetes minor version.
- Be careful with transitive API packages such as Rancher, KubeVirt, Longhorn,
  and controller-runtime.
- If a dependency error mentions two similar import paths, such as
  `go.yaml.in/yaml/v3` and `gopkg.in/yaml.v3`, treat that as a version-alignment
  problem, not a code problem.

For this project, the CLI code is small, but the generated Harvester clientset
imports many API groups. That wide dependency graph is why version alignment
matters before we even call a Harvester resource.
