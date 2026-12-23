# Table

Rows of the same kind of thing: hosts, runs, assignments.

- With `onSelect` each row gets a box and the head gets a **select-all** box. It has three looks: none, some (a dash) and all.
- When only part of the list is shown, pass `allIds`: select all takes every row the filter matches, and the bar above must say how many of them are not shown.
- Picked rows are `select-soft`. A row that waits for a person gets a 3px yellow bar (`needs`), never a yellow row.
- The first column names the row and is a row header. The head is small capitals in Martian Mono.
- Below 600px show rows as cards; do not let the page scroll sideways.
- Props: `label`, `columns` (`key`, `label`, `width`), `rows` (`id`, `needs`, one value per column), `selected`, `onSelect(ids)`, `allIds`, `foot`.
