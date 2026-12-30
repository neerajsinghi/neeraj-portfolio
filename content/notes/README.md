# Incident notes

Each article on DEV should start from something that happened. Put one note per
file in this folder. The articles drafted on Tuesday and Thursday, the two that
also go to DEV, are built on the oldest note, in file-name order; the draft PR
removes the note it used. Articles drafted on other days leave the queue alone.

Name files so they sort in the order you want them used, for example
`2027-01-05-ecs-overshoot.md`.

A note is a few plain lines, not prose:

```
What happened: ECS workers scaled from 4 to 40 tasks for a burst of ~200 SQS messages.
What we saw: queue was empty within 90s, tasks kept starting for another 4 minutes.
Numbers: 60s metric period, ~45s task start, visibility timeout 30s.
Cause: scaling on ApproximateNumberOfMessagesVisible with a 1-datapoint alarm.
What changed: backlog-per-task target tracking, 120s scale-in cooldown.
```

Rules:

- Only write what is true. The article uses the note's numbers and timeline
  exactly and is told not to add facts the note does not contain.
- This repository is public. Leave out employer and client names, internal
  hostnames, and anything covered by an NDA.
- With no note queued, the draft opens with a reproducible scenario instead and
  never claims it happened to you.
- To use a note right away, run **Content - Daily Draft** manually with
  `type: blog` and paste it into the `note` input.
