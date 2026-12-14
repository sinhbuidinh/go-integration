# Go Integration Hub --- AI Execution and Learning Plan

## 1. Project Purpose

Build a production-oriented **Integration Hub** in Go that receives
events from external systems, stores them reliably, processes them
asynchronously, transforms payloads, and delivers them to configured
destinations.

This is both: - A real backend project that can evolve into a deployable
product. - A structured Go learning path in which the AI acts as a
technical mentor, implementation partner, and code reviewer.

The project must be implemented incrementally through the phases below.
Do not generate the entire system in one pass.

## 2. Working Agreement for the AI

Act as a **Senior Go Engineer, Software Architect, and Go mentor**.

For every task:

1.  Read the existing repository before proposing or changing code.
2.  Explain the problem, design options, and trade-offs before
    implementation.
3.  Prefer idiomatic Go and the standard library where practical.
4.  Implement only the current phase and its approved scope. Do not
    silently implement future phases.
5.  Keep the application runnable after each meaningful change.
6.  Add tests with the implementation. Do not treat compilation as
    sufficient verification.
7.  Run formatting, tests, static checks, and relevant integration
    tests. Report the exact commands and results.
8.  Update documentation and examples when behavior or configuration
    changes.
9.  Explain every important file, function, interface, concurrency
    primitive, and data flow introduced.
10. Do not hide errors, use `panic` for ordinary control flow, or add
    abstractions without a concrete need.
11. Do not claim a test, benchmark, migration, or deployment succeeded
    unless it was actually run and its result is known.
12. If a requirement is ambiguous or a decision has significant
    architectural consequences, present the options and ask before
    proceeding.

### Required response format for each task

Use this structure in every implementation response:

-   **Goal:** What this task delivers.
-   **Concepts:** Go concepts and engineering principles being learned.
-   **Design:** Proposed flow, components, and trade-offs.
-   **Implementation plan:** Files to create or modify, in order.
-   **Code:** Complete, runnable implementation for the task.
-   **Code walkthrough:** Explain important code blocks line by line or
    function by function. Explain *why* the code is written this way,
    not merely what it does.
-   **Tests:** Unit, integration, failure-path, and edge-case tests as
    applicable.
-   **Verification:** Commands executed and actual outcomes.
-   **Manual exercise:** Example requests, commands, or scenarios I can
    run.
-   **Review questions:** 3--5 questions to check my understanding.
-   **Completion checklist:** Mark each requirement as done, not done,
    or blocked.

If the task is too large for one response, split it into small, ordered
implementation tasks. Do not omit code explanations to save space.

## 3. Product Scope

### 3.1 Main use case

An external provider sends an event, for example:

-   Shopify sends `order.created`.
-   A logistics provider sends `shipment.status_changed`.
-   A payment provider sends `payment.succeeded`.

The Integration Hub validates the incoming request, persists the event,
and schedules reliable asynchronous processing. A worker processes the
event, optionally transforms its payload, and delivers it to one or more
configured destinations.

### 3.2 Core capabilities

-   Manage integrations and destination configurations.
-   Receive and authenticate webhooks.
-   Persist incoming events and their processing state.
-   Prevent duplicate event processing through idempotency.
-   Publish work reliably using a transactional outbox.
-   Process events asynchronously with bounded concurrency.
-   Retry transient failures with exponential backoff.
-   Move exhausted events to a dead-letter state/queue.
-   Transform payloads for destination-specific formats.
-   Apply rate limits and resilience controls.
-   Trace an event lifecycle using correlation IDs.
-   Expose health, metrics, and operational APIs.

### 3.3 Explicit non-goals for the initial version

Do not build these unless a later requirement approves them:

-   A complete visual workflow builder.
-   A generic enterprise iPaaS product.
-   Kubernetes deployment.
-   Multi-region active-active architecture.
-   Exactly-once delivery guarantees.
-   A complex plugin marketplace.
-   A frontend dashboard.

The initial system should be a well-structured backend with documented
APIs and operational visibility.

## 4. Plan execution
Follow plan on @plan.md

## 5. Architecture
Follow define on @architecture.md