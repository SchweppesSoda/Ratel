# Frontend deletion lifecycles

An application that creates a Codex conversation owns its frontend records, its user-visible retention policy and its recovery workflow. Cross-store deletion needs a durable state for each committed step.

## Cindy 0.1.23 observation

In the tested installation, deleting a conversation in the UI left a session with `status='deleted'`. Messages and the Codex conversation ID could remain in the frontend database, and the index and rollout could remain in its separate Codex home.

A frontend can make its retention period, recovery entry point, message purge schedule and timing of `thread/delete` explicit. If the native thread has already been permanently deleted, restoration should show that outcome. A privacy deletion request also needs a defined physical-purge policy.

```text
active → deletion_requested → codex_deleted → frontend_purged
                         ↘ retry_required
```

Persist each transition before proceeding. Reconcile an uncertain native result before sending another request.

## Codex frontends

Stop active work and wait for writes to finish. Bind the full thread ID, physical home, frontend owner and delete request. The app-server's `thread/delete` can remove active or archived threads and their spawned child threads. Surface the full cascade during approval, account for a missing rollout, and verify that both index and active/archived rollout entries are gone. Exercise schema changes, crashes, disk exhaustion, sharing violations and app-server timeouts. Expose retention and permanent deletion as distinct user actions. [Codex app-server API](https://learn.chatgpt.com/docs/app-server#api-overview)

Ratel models frontend residue, native conversations and proposed actions separately. The native request and an exact frontend cleanup have independent authorization and verification requirements. See the [operation contract](agent-operation-contract.md).
