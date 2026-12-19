---
category: Added
---

- **Contact employee change personal event** — registers `user_contact_emp_modify` (category `contact`, `ruleType=all`, public) so `dws event list --category contact`, `dws event schema user_contact_emp_modify --flatten`, and `dws event consume user_contact_emp_modify --flatten -f ndjson` cover organization-member title and dept changes delivered by the organization service. The flattened projection aligns with the publisher body (`bizid`, `corpid`, `orgId`, `targetUid`, `staffId`, `changedFields`, `title{prev,curr}`, `dept{prevChains,curChains}`, `occurTime`) and fails closed on a missing business identity, empty `changedFields`, a changed field without its section, or an unsupported field, emitting the raw envelope with a warning instead of an empty projection. Event delivery still requires platform event registration and the org subscription provider; catalog visibility does not mean the event is live in the current environment.
