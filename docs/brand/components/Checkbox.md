# Checkbox

A box to tick for picking things from a list, or for a choice that is saved with a form.

- On is `select` purple. It never turns orange, and never green for "good".
- `indeterminate` is the third look, a dash: some of the rows below are picked, not all. Only a select-all box uses it. Clicking it picks all.
- Always give it words: `label`, or `aria-label` in a table.
- A setting that applies at once is a `Switch`. One choice out of two to four is a `Segmented`.
- Props: `checked`, `indeterminate`, `label`, `disabled`, `onChange(checked)`.
