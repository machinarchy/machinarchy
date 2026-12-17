# ApprovalBanner

A change raised for a yes: what will happen, where, who asked, and the exact command, with Approve and Reject. It's the product form of the brand's banner: a yellow pennant and an `attention-soft` header, because it waits on a person. Use it in the approvals queue and at the top of a run that is waiting.

- Props: `title` (what will happen, in plain words), `requester` (a person, or a token such as `token: claude-oncall`), `targets` (a count and a selector, e.g. "3 hosts · role=web"), `when`, `command` (the `CommandPreview` props), `approveLabel`, `onApprove`, `onReject`.
- The approver must see the `CommandPreview`: never approve a summary alone.
- Only one primary button: the approval. Rejecting is never styled as dangerous.
