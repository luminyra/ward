# ward/authz

[ward](https://github.com/luminyra/ward)'s delegation protocol: who a Ward access token stands for, and whether that actor may do one action on one resource now. Coffer and Atoll ask ward through it, and ward serves it.

```sh
go get github.com/luminyra/ward/authz
```

`NewClient(origin)` calls a ward: `Current` resolves a token's actor, a user or a machine, `Principals` returns the caller and others with their state and roles as they are now, `Create`, `Get` and `Revoke` manage grants, and `Check` decides. `Handler` serves the protocol from ward's database. The module depends on [seal](https://github.com/luminyra/seal) alone, so a consumer does not take on ward's own dependencies.

[Delegated access](../README.md#delegated-access-to-coffer-and-atoll) in ward's README describes the roles, limits and status codes.

ward's module, up to v0.23.1, holds a package of the same path. A module that requires this one must not also require such a version of `github.com/luminyra/ward`: Go reports the import as ambiguous.
