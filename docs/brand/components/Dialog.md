# Dialog

A question or a short form in the middle of the page.

- The title is the question: "Is this really web-14?". The buttons answer it with verbs, never "OK".
- Buttons on the right: the way out first, the main one last. `aside` holds one quiet link on the left.
- A dialog that removes something uses the `danger` button and names what is removed.
- The page behind is dimmed. Whoever shows it moves the focus in, keeps it there, closes on Esc and gives the focus back.
- Longer than one screen, or worked on beside the list: use a `Drawer`.
- Props: `title`, `children`, `actions`, `aside`, `onClose`.
