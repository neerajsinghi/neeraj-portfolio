# Comment replies

Reply batches drafted by **Content - Comment Replies**. Each file lists reader
comments on DEV articles and LinkedIn posts that have no answer yet, with a
drafted reply for each.

A batch arrives as a pull request. Before merging:

- edit any `reply` text on the branch;
- set `reply` to `""` to leave a comment unanswered (do not delete the entry,
  or the next run drafts it again);
- entries with an empty `reply` and a `note` were skipped on purpose, for
  example spam.

Merging the pull request posts the replies. Files stay here as the record of
which comments have been handled.
