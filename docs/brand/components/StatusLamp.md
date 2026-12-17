# StatusLamp

Two small lamps, Rivet's eyes, plus words that say how a host or run is doing. The words are always shown: colour alone never carries the meaning.

- `ok`: both lamps lit in `ok`. Use for healthy and reachable.
- `attention`: one lamp lit in `attention`. Use when something is waiting for a person (key approval, run approval).
- `working`: both lamps pulse in `accent` blue. Use while a run is in progress. The pulse stops when reduced motion is on.
- `danger`: both lamps lit in `danger`. Use for failed or unreachable.
- `idle`: steel lamps. Use when the host is unknown, not checked yet, or paused.
- `done`: both lamps lit in `done` grey-green. Use for things finished on purpose: approved, applied, merged. Healthy stays green.
- Props: `state` and an optional `label` to replace the default words. Keep labels to one to three words.
