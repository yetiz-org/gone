# goai test fixtures

Packages under this directory exist only for goai's tests. Nothing outside the
tests imports them.

They are separate packages because the tests need types that share a name but
live at different import paths. Reflection tells such types apart by
`PkgPath`, and the docstring path resolves them through real import paths, so
the types cannot be declared inside a `_test.go` file. Odd directory and type
names, such as `til~de`, `dot.x` or `ptr`, are part of the test input; renaming
them changes what the tests cover.

| Directory | What it covers |
|---|---|
| `collision/first/models`, `collision/second/models` | Two `User` types with the same package and type name at different import paths must get different component keys. |
| `docaliasschema` | A docstring `schemaType` that names an imported generic type through an import alias. `docstring_alias_shadow_test.go` also imports this package as `docschemafixture`, so a docstring must resolve that alias from its own file's imports, not from another file in the same package. |
| `docschemafixture` | A docstring `schemaType` that names an imported type, directly or through a local type alias. |
| `dot.x`, `dot/x` | A `.` and a `/` in import paths spell the same dotted component key, so two `T` types must still be kept apart. |
| `dotpkg/a.b/p`, `dotpkg/a/b/p` | The same clash one level deeper, for `Item` types whose full keys spell alike. |
| `dotpkg/q/p` | An `Item` that shares its package name and type name with the one in `dotpkg/a.b/p`. |
| `embedfixture` | Fields of a struct embedded from another package are promoted the way `encoding/json` promotes them, and a JSON value wrapper is not promoted. |
| `enumfixture` | Enum values registered for a named scalar type declared in another package. |
| `generic/page`, `generic/outer` | Imported generics, including a generic whose type argument is forwarded to a generic from another package. |
| `lookalike` | Generic types named `ptr` and `array`, the words a readable component key spells `*T` and `[]T` with, so `Box[ptr[int]]` and `Box[*int]` must not share a key. The lowercase names break the `_PascalCase` naming rule on purpose. |
| `lookalike/ptr` | A package named `ptr`, for the same clash through a package name. |
| `pkgname/schema-v1` | A package whose declared name (`schema`) differs from its directory name; an unaliased import must use the declared name. |
| `selfalias/box` | `Box` refers to `models.User` through its own file's `models` import; that import takes precedence over the caller's `models` alias, which names `selfalias/box` itself. |
| `til~de`, `til~de/p`, `other/til~de` | Path characters that a component key does not allow (`~`) are hashed alike on both paths. `other/til~de` reuses the directory name, `til~de/p` shares its package and type name with `dotpkg/q/p`, and `Ωitem` is a type name that sanitizing changes. |
| `timeshadow` | A package imported under the alias `time` must not be mistaken for the standard library's `time.Time`. |
