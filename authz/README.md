# ward/authz

[ward](https://github.com/luminyra/ward)'s principal lookups: who holds a Ward access token, and the state and roles that they and others have now. Coffer and Atoll ask ward through it, and ward serves it.

```sh
go get github.com/luminyra/ward/authz
```

`NewClient(origin)` calls a ward, and `NewClientWith` calls it with an HTTP client that proves which service asks. `Principals` returns the caller, a user or a machine, and up to 16 others that the caller may know of. It fails with `ErrDenied` for a token that is not good now, and with `ErrUnavailable` when ward cannot tell; `ErrDisabled`, for a ward without `authz.enabled`, and `ErrRateLimited` match it too. `NewHandler` serves the API from ward's database. The module depends on [seal](https://github.com/luminyra/seal) alone, so a consumer does not take on ward's own dependencies.

[Principal lookups](../README.md#principal-lookups-for-coffer-and-atoll) in ward's README describes the roles, limits and status codes.

ward's module, up to v0.23.1, holds a package of the same path. A module that requires this one must not also require such a version of `github.com/luminyra/ward`: Go reports the import as ambiguous.
