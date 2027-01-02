# Triage Labels

Skills name five triage roles. Of these, only `wontfix` has a label in this repository's issue tracker.

| Role              | Label in our tracker | Meaning                                  |
| ----------------- | -------------------- | ---------------------------------------- |
| `needs-triage`    | none                 | Maintainer needs to evaluate this issue  |
| `needs-info`      | none                 | Waiting on reporter for more information |
| `ready-for-agent` | none                 | Fully specified, ready for an AFK agent  |
| `ready-for-human` | none                 | Requires human implementation            |
| `wontfix`         | `wontfix`            | Will not be actioned                     |

For a role without a label, do not pass it to `gh issue edit --add-label`, which fails, and do not create the label
unless asked. Say in your reply which role applies.
