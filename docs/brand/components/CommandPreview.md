# CommandPreview

A read-only line that shows exactly what will run, before it runs: the program, each argument as it will be passed, and that no shell is involved. Put it above every Run or Approve button, and update it live as a form changes.

- Props: `program` (an absolute path), `args` (an array, one element per argument, never one joined string), `targets` (a count), `timeout`.
- Arguments use `ember-text`, so the parts that came from inputs stand out.
- It always says "shell off". That's the product's promise; never hide it.
