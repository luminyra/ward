# ward/api

The contract of [ward](https://github.com/luminyra/ward), shared by its server and the apps that call it:

- `proto`: the gRPC services, with their HTTP bindings and access rules.
- `gen/go`: the generated Go.

The event types are in [`github.com/luminyra/ward/event`](../event), a module of their own that depends on dove/envelope alone.

A Go backend uses it through [`sdk`](https://github.com/luminyra/ward/tree/main/sdk/go).
