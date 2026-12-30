# Comment replies

Reply batches drafted by **Content - Comment Replies**. Each file lists reader
comments on DEV articles and LinkedIn posts that have no answer yet, with a
drafted reply for each.

Only comments addressed to you are listed: comments on the post itself and
replies to your own comments. A reader replying to another reader is their
conversation and gets no draft, unless the reply mentions you on DEV. LinkedIn
does not say which comment a reply answers, so in a thread you have not joined
the draft answers the top comment and the replies under it are left alone.

A batch arrives as a pull request. Before merging:

- edit any `reply` text on the branch;
- set `reply` to `""` to leave a comment unanswered (do not delete the entry,
  or the next run drafts it again);
- entries with an empty `reply` and a `note` were skipped on purpose, for
  example spam.

Merging the pull request posts the replies. Files stay here as the record of
which comments have been handled.

DEV replies are marked on DEV as AI-assisted, because a model drafted them;
that holds even when you rewrite one.

Closing the pull request without merging declines the whole batch: nothing is
posted and those comments are not drafted again. To answer some and decline
others, blank the ones you do not want and merge.
