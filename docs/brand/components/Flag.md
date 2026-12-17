# Flag

A small rust flag that a host raises when it needs a person. It sits beside a `StatusLamp` in lists and on host pages.

- Pass the reason as `children`, in two or three words: "Key approval", "Check failed", "Drift found".
- Draw it in `attention` yellow on `attention-soft`, with text in `attention-text`.
- One flag per host. When there are several reasons, show the most urgent and put the count on the host page.
