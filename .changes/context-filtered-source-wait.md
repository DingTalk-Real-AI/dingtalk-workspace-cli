fix(context): make source status --wait respect an explicit source selection

Wait for every selected source's identity, complete publication stages and artifact counts without being blocked by a non-failed space summary. Missing, duplicate or unexpected source identities cannot report success. Preserve the server's raw space summary in pages and include the selected sourceScopeIds in wait results; root failures, refresh generation fences and unfiltered space waits retain their existing behavior.

Full source manifest additions now suggest a continuation scoped to the source IDs in their confirmed receipts.
