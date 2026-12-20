# Jev / System One access verification

Verification date: 2026-11-03. Protocol basis: TypeSafe official `https://api.typesafe.ai/openapi.json` (OpenAPI 3.1.0, API schema 0.2.0).

## Request and configuration

- Submit `model`, `state`, and the named `questions` via `POST /v1/systemone` using the Bearer API Key. Interception decisions use `choice` questions and `allow / ask / deny` criteria.
- `GET /v1/models` returns `models[].name`, not OpenAI's `data[].id`. The model management page can load the models available for the account, and the default alias is `jev-latest`.
- Base URL can be filled with service root address, `/v1` or complete `/v1/systemone` address; only HTTP(S) is accepted, query parameters and fragments are not accepted.
- Use the independent agent in the configuration; empty agent is directly connected and does not inherit the process agent environment. Jev configuration can only be used to intercept referees and cannot be set to chat or mission models.

## Judgment and failure handling

- Verify `answers.decision`'s type, verdict value, required confidence, and three probability fields. Confidence and probability must be finite numbers 0–1; invalid responses enter the existing retry/failure policy and are not considered valid release results.
- Results below the configured threshold are transferred to manual approval; when the evidence is incomplete or truncated, Jev's `allow` is transferred to `ask`.
- HTTP errors, format errors, and cancellation/timeouts as call failures; production calls respect the referee single timeout and retry configuration. The connection test and model list query are limited to 30 seconds.
- Accounting uses the official `usage.input_tokens / output_tokens`; review records retain input and configuration summaries.

## Validation scope

Automated testing covers model list native protocols, proxies, URL canonicalization, normal verdict, exception response, low confidence, evidence truncation, usage and management interface wiring; front-end type checking, static export and existing front-end API regression testing are also included in release verification.

**No real Jev API Key is used to call the production service. ** The virtual machine does not save the Jev profile, and the currently enabled referee is another model. Protocol and simulated service testing cannot prove actual account permissions, balances, service accessibility, or model judgment accuracy; Jev configurations should still be saved and connection tests and business sample acceptance should be performed before going online.

This new version includes Jev features and the above fixes. History `v0.3.25` does not contain Jev access; restoring a virtual machine to this version will not deploy Jev functionality.
