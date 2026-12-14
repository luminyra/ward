# ward/api

The contract of [ward](https://github.com/luminyra/ward), shared by its server and the apps that call it:

- `proto`: the gRPC services, with their HTTP bindings and access rules.
- `gen/go`: the generated Go.
- `event`: the bodies of the webhooks.

A Go backend uses it through [`sdk`](https://github.com/luminyra/ward/tree/main/sdk).
