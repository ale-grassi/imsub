# ImSub Flows & State Machines

Living architecture map of `imsub`'s runtime flows, state machines, and invariants.
For exact auto-generated tables of commands, callbacks, enums, job schedules, HTTP routes, Redis keys, and TTLs, see [docs/reference.md](reference.md).

> **Drift protection:** `go test ./cmd/imsub-docgen` fails if any callback verb, background job, group policy, subscription-end grace value, EventSub type, or `gallery:<id>` tag below drifts from the code.

---

## 1. Viewer Link & Join

Viewers link a Telegram account to a Twitch account via OAuth, receive single-use join-request invite links (`imsub-<uid>-<name>`, 60m TTL), and are approved on `chat_join_request`.

```mermaid
sequenceDiagram
    participant V as Viewer (Telegram DM)
    participant B as Bot
    participant H as HTTP (/auth/*)
    participant T as Twitch API
    participant R as Redis
    participant G as Telegram Group

    V->>B: /start (or viewer:refresh)
    B->>R: UserIdentity(uid)
    alt Not linked & not god-listed
        B->>R: SaveOAuthState(mode=viewer, 30m TTL)
        B-->>V: OAuth prompt (gallery:viewer-onboarding)
        V->>H: GET /auth/start/{state} -> Twitch -> GET /auth/callback
        H->>R: DeleteOAuthState (GETDEL)
        H->>T: ExchangeCode + FetchUser
        H->>R: SaveUserIdentity (displaces old TG user if Twitch ID moved)
        opt Old TG user displaced
            B->>G: KickFromGroup (displaced_user)
        end
        B->>V: Delete prompt + render linked dashboard
    end
    B->>R: ListActiveCreators + IsCreatorSubscriber + IsCreatorBlocked
    B->>R: Sync tracked sets (add eligible/invited, remove ineligible)
    B->>G: CreateChatInviteLink (creates_join_request=true, 60m TTL)
    B-->>V: Linked status + join buttons (gallery:viewer-linked-with-groups)
    V->>G: Opens invite link -> chat_join_request
    alt Link user matches & not blocked
        B->>G: ApproveChatJoinRequest + SetChatMemberTag
    else Wrong user or blocklisted
        B->>G: DeclineChatJoinRequest
    end
```

| Field | Details |
|---|---|
| **Triggers** | `/start`, `/start verify_<chat>_<sig>`, `viewer:refresh`, `viewer:open`, `viewer:verify:<chat>:<sig>`, `GET /auth/callback` (`mode=viewer`), `chat_join_request`, `channel.subscribe` EventSub |
| **Preconditions** | Viewer identity linked (or god-listed); creator active (at least one managed group); viewer subscribed and not blocked |
| **Side Effects** | Writes `imsub:oauth:{state}`, `imsub:user:{uid}`, `imsub:twitch_to_tg:{tid}`, `imsub:group:tracked:{chat}` (including invited-not-yet-joined), `imsub:user:groups:tracked:{uid}`; calls `createChatInviteLink`, `approveChatJoinRequest` / `declineChatJoinRequest`, `setChatMemberTag` |
| **Gallery Views** | `gallery:viewer-onboarding`, `gallery:viewer-linked-no-subs`, `gallery:viewer-linked-with-groups`, `gallery:viewer-linked-no-groups-yet`, `gallery:viewer-verify-not-subscribed`, `gallery:viewer-error`, `gallery:subscription-start` |
| **Entry Points** | `internal/transport/telegram/bot/viewer.go`, `internal/transport/telegram/bot/bot.go` (`onChatJoinRequest`), `internal/core/viewer.go`, `internal/usecase/viewer_oauth.go` |

---

## 2. Creator Link, Dashboard & Reconnect

Creators link their Twitch broadcaster account with `channel:read:subscriptions`, `moderation:read`, and `channel:moderate` scopes. EventSub subscriptions and subscriber dumps start only after the creator links at least one group.

```mermaid
flowchart TD
    Start["/creator (or creator:refresh / creator:menu)"] --> HasCreator{"OwnedCreatorForUser?"}
    HasCreator -->|No| Prompt["SaveOAuthState(mode=creator) -> gallery:creator-onboarding"]
    Prompt --> OAuth["GET /auth/callback -> CreatorOAuth.Complete"]
    OAuth -->|Missing scopes| Err["gallery:creator-onboarding / error"]
    OAuth -->|OK| Save["UpsertCreator (healthy)"]
    Save --> Dash["Creator Dashboard"]
    HasCreator -->|Yes| Dash
    Dash --> AuthState{"AuthStatus?"}
    AuthState -->|healthy| Healthy["Dashboard: Refresh, Manage Groups, Grace, Blocklist, Reset"]
    AuthState -->|reconnect_required| Reconnect["Dashboard shows Reconnect OAuth URL (creator:reconnect)"]
    Reconnect --> ReOAuth["GET /auth/callback (reconnect=true)"]
    ReOAuth -->|Wrong Twitch ID| Mismatch["gallery:creator-reconnect-mismatch"]
    ReOAuth -->|Same Twitch ID| Restore["UpsertCreator(healthy) + background EventSub/subscriber sync"]
```

| Field | Details |
|---|---|
| **Triggers** | `/creator`, `/start creator`, `/start link`, `/start group_<chat>`, callbacks `creator:refresh`, `creator:menu`, `creator:reconnect`, `creator:open:{groups,link_group,link_retry,grace,group_grace,policy,language,group_confirm}`, `creator:pick:{group,policy}`, `creator:exec:{link_group,policy,language,member_tags,join_alerts,group_grace,group,blocklist,grace}`, `creator:back:groups`, `GET /auth/callback` (`mode=creator`) |
| **Preconditions** | Broadcaster grants all 3 Twitch scopes; reconnect must match existing `Creator.ID` (preserving `BlocklistSyncEnabled`, `SubscriptionEndGrace`, and `LastBanSyncAt`) |
| **Side Effects** | Writes `imsub:creator:{cid}`, `imsub:creators`, `imsub:creator:by_owner:{uid}`; toggles `blocklist_sync_enabled` / `subscription_end_grace` (`off`, `24h`, `48h`, `72h`) |
| **Gallery Views** | `gallery:creator-onboarding`, `gallery:creator-reconnect-prompt`, `gallery:creator-status-no-groups`, `gallery:creator-status-active-single-group`, `gallery:creator-reconnect-mismatch`, `gallery:creator-link-group-prompt`, `gallery:creator-link-group-policy-picker`, `gallery:creator-manage-groups`, `gallery:creator-group-settings`, `gallery:creator-group-policy-picker`, `gallery:creator-group-policy-confirm`, `gallery:creator-group-policy-updated`, `gallery:creator-group-language-picker`, `gallery:creator-group-language-updated`, `gallery:creator-grace-picker`, `gallery:creator-grace-updated`, `gallery:creator-blocklist-on`, `gallery:creator-blocklist-off`, `gallery:creator-group-unregister-confirm`, `gallery:creator-group-unregistered` |
| **Entry Points** | `internal/transport/telegram/bot/creator.go`, `internal/transport/telegram/bot/creator_groups.go`, `internal/usecase/creator_oauth.go`, `internal/usecase/creator_status.go` |

---

## 3. Group Link (`RequestChat` & `/linkgroup`), Migration & MTProto Bootstrap

Primary linking runs privately inside the creator's DM via Telegram's native `KeyboardButtonRequestChat` (`creator:open:link_group` -> `chat_shared` -> private 3-policy picker `creator:exec:link_group:<policy>:<chat>`). In-group `/linkgroup` remains available as a fallback and for binding forum topics (`RegistrationThreadID`). Basic-group to supergroup upgrades (`migrate_to_chat_id`) atomically migrate all Redis keys and member indices to the new supergroup ID.

```mermaid
sequenceDiagram
    participant A as Creator Admin (DM or Group)
    participant B as Bot
    participant R as Redis
    participant T as Twitch API
    participant M as MTProto Client

    alt Primary DM flow (RequestChat)
        A->>B: creator:open:link_group (or /start link)
        B-->>A: RequestChat keyboard (gallery:creator-link-group-prompt)
        A->>B: message.chat_shared (group + bot admin rights granted)
        B-->>A: Private 3-policy picker (gallery:creator-link-group-policy-picker)
        A->>B: creator:exec:link_group:<policy>:<chat>
    else Fallback / Forum topic flow
        A->>B: /linkgroup (in group/topic)
        B-->>A: Policy picker (gallery:group-policy-prompt)
        A->>B: group:pick:<policy>:<chat>[:<thread>]
    end
    B->>R: RegisterManagedGroup (observe [legacy observe_warn] | grace_7d | kick)
    par Background Follow-Up
        B->>T: EnsureEventSubs + DumpCurrentSubscribers
        opt MTProto enabled & bot has invite/kick rights
            B->>M: CreateBootstrapInviteLink (10m) -> DumpMembersViaInvite
            M-->>B: Existing member IDs
            B->>R: Eligible -> tracked; ineligible -> untracked (kick immediately if policy=kick)
        end
    end
```

| Field | Details |
|---|---|
| **Triggers** | `creator:open:link_group`, `message.chat_shared`, `creator:exec:link_group:<policy>:<chat>`, fallback `/linkgroup` + `group:pick:<policy>:<chat>[:<thread>]`, `message.migrate_to_chat_id` |
| **Preconditions** | Caller is group admin and linked creator; bot is admin with `can_invite_users` and `can_restrict_members` |
| **Side Effects** | Writes `imsub:group:{chat}`, `imsub:groups`, `imsub:groups:by_creator:{cid}`; migrates all group/member keys on `migrate_to_chat_id`; creates EventSubs (`channel.subscribe`, `channel.subscription.end`, and `channel.ban`/`channel.unban` if blocklist sync enabled); dumps subscribers; optional MTProto bootstrap populates `tracked`/`untracked` sets |
| **Gallery Views** | `gallery:creator-link-group-prompt`, `gallery:creator-link-group-policy-picker`, `gallery:group-not-group`, `gallery:group-not-admin`, `gallery:group-not-creator`, `gallery:group-setup-permissions`, `gallery:group-permissions-blocked`, `gallery:group-policy-prompt`, `gallery:group-policy-prompt-existing-members`, `gallery:group-registration-registered`, `gallery:group-settings-warnings` |
| **Entry Points** | `internal/transport/telegram/bot/creator_groups.go`, `internal/transport/telegram/bot/groups.go`, `internal/adapter/redis/managed_group.go` (`MigrateManagedGroup`), `internal/usecase/group_registration.go`, `internal/usecase/creator_activation.go`, `internal/core/group_bootstrap.go` |

---

## 4. Per-Member State Machine (`(group, user)`)

Every non-admin, non-bot human user in a managed group moves through these tracked/untracked/removed states.

```mermaid
stateDiagram-v2
    [*] --> None
    None --> Tracked: /start invite created (invited)\nor join approved\nor eligible on chat_member/message/bootstrap\nor god-listed
    None --> Untracked: Ineligible on chat_member/message/bootstrap\n(observe / observe_warn / grace_7d)
    None --> Kicked: Ineligible on chat_member/message/bootstrap\n(policy=kick or blocklisted)
    Untracked --> Tracked: Viewer links Twitch & subscribes\n(/start, chat_member, message, or sweep check)
    Untracked --> Kicked: enforce_group_kick_policy (15m)\nor enforce_group_grace_policy (3h, >7d)\nor channel.ban
    Tracked --> GracePending: channel.subscription.end\n(creator grace 24h/48h/72h)
    GracePending --> Tracked: channel.subscribe (CancelGrace)\nor subscriber cache true on grace check
    GracePending --> Kicked: process_subscription_end_grace (15m, due)\n-> KickFromGroup + DM
    Tracked --> Kicked: channel.subscription.end (grace=off)\nor channel.ban\nor /reset / unlink (kick)
    Tracked --> None: chat_member left/banned\nor /start ineligible\nor unlink (keep)
    Untracked --> None: chat_member left/banned\nor privacy_retention (12h)
    Kicked --> None: Cleanup tracked/untracked sets & tag
```

| Field | Details |
|---|---|
| **Triggers** | `chat_member`, group messages (debounced 15m tracked / 30m untracked / 2m failed kick), `chat_join_request`, `/start`, MTProto bootstrap, EventSub, periodic sweeps |
| **Invariants** | Tracked and untracked sets for `(chat, uid)` are mutually exclusive; god-listed users always resolve as tracked and suppress removal notifications; `"tracked"` includes invited-not-yet-joined viewers |
| **Side Effects** | Updates `imsub:group:tracked:{chat}`, `imsub:user:groups:tracked:{uid}`, `imsub:group:untracked:{chat}`, `imsub:group:member:{chat}:{uid}`, `imsub:group:member_tag:{chat}:{uid}` |
| **Entry Points** | `internal/transport/telegram/bot/groups_membership.go`, `internal/core/member_eligibility.go`, `internal/core/member_tag_sync.go` |

---

## 5. Subscription End & Grace Period

When Twitch delivers `channel.subscription.end`, ImSub either kicks immediately (`off`) or schedules a delayed removal (`24h`, `48h`, `72h`). Resubscribing cancels the pending grace job.

```mermaid
flowchart TD
    SubEnd["POST /webhooks/twitch: channel.subscription.end"] --> Dedupe{"EventProcessed(msgID)?"}
    Dedupe -->|Yes| Dup["200 duplicate ignored"]
    Dedupe -->|No| RemoveSub["RemoveCreatorSubscriber"]
    RemoveSub --> CheckGrace{"Creator.SubscriptionEndGrace?"}
    CheckGrace -->|off| ImmKick["RemoveUserCreatorByTwitch + KickFromGroup (sync)"]
    ImmKick --> ImmDM["Async DM: gallery:subscription-end"]
    CheckGrace -->|24h / 48h / 72h| Schedule["UpsertSubscriptionEndGrace (due = now + grace)"]
    Schedule --> GraceDM["Async DM: gallery:subscription-grace-start"]
    GraceDM --> Wait{"Before DueAt?"}
    Wait -->|channel.subscribe arrives| Cancel["AddCreatorSubscriber + CancelGrace + DM gallery:subscription-start"]
    Wait -->|DueAt passes| Job["process_subscription_end_grace (15m)"]
    Job --> StillSub{"IsCreatorSubscriber?"}
    StillSub -->|Yes| DeleteJob["DeleteSubscriptionEndGrace"]
    StillSub -->|No| Kick["KickFromGroup + RemoveTrackedGroupMember + DM gallery:subscription-end"]
```

| Field | Details |
|---|---|
| **Triggers** | `channel.subscription.end`, `channel.subscribe`, job `process_subscription_end_grace` (15m) |
| **Preconditions** | Valid Twitch HMAC (±10m), unique message ID (1h dedupe TTL), viewer linked and not god-listed |
| **Side Effects** | Updates `imsub:creator:subscribers:{cid}`, `imsub:sub_end_grace:{jobID}`, `imsub:sub_end_grace:due`, `imsub:sub_end_grace_lock:{jobID}`; calls `banChatMember`+`unbanChatMember`, sends DM |
| **Gallery Views** | `gallery:subscription-start`, `gallery:subscription-grace-start`, `gallery:subscription-end` |
| **Entry Points** | `internal/transport/http/handlers/eventsub_webhook.go`, `internal/core/subscription.go`, `internal/usecase/subscription_end.go`, `internal/jobs/tasks.go` |

---

## 6. Creator Blocklist Sync

When enabled by a creator, permanent Twitch bans prevent invite generation, decline join requests, and kick banned users from all managed groups. Temporary timeouts are ignored before Redis dedupe.

```mermaid
flowchart LR
    Enable["creator:exec:blocklist (toggle on)"] --> Sync["SyncCreatorBlocklist + EnsureEventSubs (channel.ban / channel.unban)"]
    Ban["EventSub channel.ban"] --> Perm{"IsPermanent?"}
    Perm -->|No timeout| NoOp["204 No Content (no Redis dedupe)"]
    Perm -->|Yes| AddBan["AddCreatorBlockedUser -> KickFromGroup (blocklist)"]
    Unban["EventSub channel.unban"] --> RemBan["RemoveCreatorBlockedUser (does not auto-reinvite)"]
    Hourly["reconcile_blocklists (1h)"] --> Dump["FetchBannedUsers -> ReplaceCreatorBlockedUsers -> Kick newly banned"]
```

| Field | Details |
|---|---|
| **Triggers** | `creator:exec:blocklist`, `channel.ban`, `channel.unban`, job `reconcile_blocklists` (1h) |
| **Preconditions** | `Creator.BlocklistSyncEnabled == true`, creator has `moderation:read` & `channel:moderate` scopes |
| **Side Effects** | Updates `imsub:creator:blocked:{cid}`, `imsub:creator:{cid}` (`last_ban_sync_at`); kicks matching Telegram users |
| **Gallery Views** | `gallery:creator-blocklist-on`, `gallery:creator-blocklist-off` |
| **Entry Points** | `internal/core/blocklist.go`, `internal/transport/http/handlers/eventsub_webhook.go`, `internal/jobs/tasks.go` |

---

## 7. Group Policy Sweeps & Periodic Maintenance

Background sweeps reconcile Twitch caches, enforce unverified-member policies (including retroactively after a creator switches a group's policy), sync Telegram member tags, and maintain operational hygiene.

```mermaid
flowchart TD
    ReconcileSubs["reconcile_subscribers (15m)"] --> SubCache["Refresh imsub:creator:subscribers:{cid}"]
    ReconcileES["reconcile_eventsubs (1h)"] --> ESState["Ensure required EventSubs + app user.authorization.revoke"]
    KickJob["enforce_group_kick_policy (15m)"] --> KickCheck["Groups with policy=kick: promote eligible or kick untracked"]
    GraceJob["enforce_group_grace_policy (3h)"] --> GraceCheck["Groups with policy=grace_7d: promote eligible or kick untracked > 7d"]
    TagJob["sync_member_tags (1h)"] --> Tags["Reconcile Telegram member tags for enabled groups"]
    OpsJobs["integrity_audit (24h)\ncleanup_stale_creators (24h)\ncleanup_dead_groups (24h)\nprivacy_retention (12h)\nsync_product_metrics_snapshot (30m)\ncreator_metrics_snapshot (1h)\nbackup_redis (6h optional)"] --> Health["Metrics, stale/dead cleanup, retention purge, S3 backups"]
```

| Field | Details |
|---|---|
| **Triggers** | Scheduled jobs (`reconcile_eventsubs`, `reconcile_subscribers` [also enforces lapsed tracked members after clean subscriber sync], `reconcile_blocklists`, `enforce_group_grace_policy`, `enforce_group_kick_policy`, `sync_member_tags`, `integrity_audit`, `cleanup_stale_creators`, `cleanup_dead_groups`, `privacy_retention`, `sync_product_metrics_snapshot`, `creator_metrics_snapshot`, `backup_redis`) |
| **Policies Covered** | `observe` / legacy `observe_warn` (Allow + strict-ephemeral notices to joining user & human admins), `grace_7d` (Remove after 7 days + strict-ephemeral notices to joining user & human admins), `kick` (Remove now + best-effort user DM + strict-ephemeral notices to human admins + 15m retry sweep) |
| **Side Effects** | Enforces missed `channel.subscription.end` removals/grace during `reconcile_subscribers`; promotes newly eligible untracked members to tracked; kicks ineligible untracked members; sends strict-ephemeral join notices (never falling back to public group posts); updates member tags; cleans up creators with 0 linked groups after 30d and `reconnect_required` creators after 60d (30d warning DM, keeps group members); unregisters dead managed groups whose bot-removal webhook was missed; purges expired untracked observations, orphaned consent records, and stale receipt index entries; writes metrics & pruned S3 backups |
| **Gallery Views** | `gallery:group-untracked-join-warning`, `gallery:group-join-notice-admin-grace`, `gallery:group-join-notice-admin-kick`, `gallery:group-join-notice-user-allow`, `gallery:group-join-notice-user-grace`, `gallery:group-join-notice-user-kick-dm`, `gallery:creator-group-policy-picker`, `gallery:creator-group-policy-confirm`, `gallery:creator-group-policy-updated`, `gallery:creator-unlinked-cleaned-up`, `gallery:creator-reconnect-final-warning`, `gallery:creator-reconnect-cleaned-up` |
| **Entry Points** | `internal/app/schedules.go`, `internal/jobs/tasks.go`, `internal/jobs/stale_creators.go`, `internal/jobs/dead_groups.go`, `internal/jobs/backup.go`, `internal/jobs/creator_metrics.go`, `internal/core/reconcile.go`, `internal/core/reconcile_lapsed.go` |

---

## 8. Token Revocation & `reconnect_required`

If Twitch revokes a creator's token (via `user.authorization.revoke`, EventSub `authorization_revoked`, or HTTP 401 refresh failure), the creator transitions to `reconnect_required` and receives a throttled DM with a reconnect OAuth link.

```mermaid
flowchart TD
    Source["user.authorization.revoke\nor EventSub authorization_revoked\nor 401 token refresh fail"] --> Who{"Linked creator?"}
    Who -->|Viewer only| Ignore["Ignore (preserve viewer access)"]
    Who -->|Creator| Mark["MarkCreatorAuthReconnectRequired"]
    Mark --> Notify["NotifyCreatorReconnectRequired (throttled DM -> gallery:creator-reconnect-prompt)"]
    ESFail["EventSub notification_failures_exceeded"] --> Recreate["Recreate EventSub subscription"]
```

| Field | Details |
|---|---|
| **Triggers** | `user.authorization.revoke`, EventSub revocation (`authorization_revoked`, `notification_failures_exceeded`), 401 during subscriber/blocklist sync |
| **Preconditions** | Only creators are marked `reconnect_required`; viewer-only revocations are ignored |
| **Side Effects** | Updates `imsub:creator:{cid}` (`auth_status=reconnect_required`, `auth_error_code`, `auth_status_changed_at`, `last_reconnect_notice_at`); sends owner reconnect DM; emits operator alert |
| **Gallery Views** | `gallery:creator-reconnect-prompt`, `gallery:creator-reconnect-mismatch` |
| **Entry Points** | `internal/core/eventsub.go`, `internal/core/creator_auth.go`, `internal/core/blocklist.go`, `internal/transport/telegram/bot/creator.go` |

---

## 9. Reset, Unlink & Privacy Export

Users export their stored JSON snapshot directly from `/info` (`reset:export`). Deletion (`/reset` or `reset:open`) is a streamlined 2-step flow without callback `origin` threading: single-role users jump straight to confirmation (with inline keep/remove buttons and tracked member counts for creators), while dual-role users pick scope first. Unlinking via `/unlinkgroup` sends a strict-ephemeral deep link straight to the single DM unlink confirmation screen.

```mermaid
flowchart TD
    Info["/info -> gallery:info"] --> Export["reset:export -> SendDocument JSON"]
    Open["/reset or reset:open"] --> Scopes{"Roles present?"}
    Scopes -->|Neither| Empty["gallery:reset-empty -> reset:menu"]
    Scopes -->|Single role| Confirm["Confirm deletion (gallery:reset-confirm-viewer / creator)"]
    Scopes -->|Both roles| Picker["Scope picker (gallery:reset-scope-picker)"]
    Picker --> ScopePick["reset:pick:<scope>"] --> Confirm
    Confirm --> Exec["reset:exec:<scope>[:<keep_members|kick_tracked_members>]"]
    Confirm -->|Back| Back["reset:back / reset:menu -> role dashboard"]
    Exec --> Delete["Delete Redis state, revoke tokens/EventSubs (only when 0 groups remain), record localized receipt"]
    Delete --> Cleanup{"Kick tracked chosen?"}
    Cleanup -->|Yes| Queue["Enqueue MemberCleanupJob -> process_member_cleanup_jobs (3m) -> gallery:cleanup-reset-warning"]
    Cleanup -->|No| Done["gallery:reset-done-viewer / creator / both"]
    Unlink["/unlinkgroup (ephemeral DM deep link) -> /start unlink_<chat> -> creator:exec:group"] --> Unreg["GroupUnregistrationUseCase (keep or kick cleanup job)"]
```

| Field | Details |
|---|---|
| **Triggers** | `/reset`, `/info`, `/unlinkgroup`, `/start unlink_<chat>`, callbacks `reset:{open,pick,back,menu,exec,export}`, `creator:exec:group:<keep\|kick>:<chat>`, job `process_member_cleanup_jobs` (3m) |
| **Side Effects** | Deletes viewer/creator/group keys; revokes Twitch tokens & EventSubs (keeping EventSubs intact when other managed groups remain); creates `imsub:cleanup_job:{id}` & `imsub:privacy:receipt:{uid}:{rid}`; sends JSON export document on `reset:export` |
| **Gallery Views** | `gallery:reset-empty`, `gallery:reset-scope-picker`, `gallery:reset-confirm-viewer`, `gallery:reset-confirm-viewer-no-groups`, `gallery:reset-confirm-creator`, `gallery:reset-confirm-creator-no-groups`, `gallery:reset-confirm-both`, `gallery:reset-confirm-feedback`, `gallery:reset-done-viewer`, `gallery:reset-done-creator`, `gallery:reset-done-both`, `gallery:reset-done-feedback`, `gallery:reset-error`, `gallery:cleanup-reset-warning`, `gallery:group-unregister-prompt`, `gallery:info` |
| **Entry Points** | `internal/transport/telegram/bot/reset.go`, `internal/transport/telegram/bot/privacy.go`, `internal/transport/telegram/bot/member_cleanup.go`, `internal/core/reset.go`, `internal/usecase/reset.go`, `internal/usecase/group_unregistration.go` |

---

## 10. Bot Capability Health & Auto-Unregister

`my_chat_member` updates monitor the bot's admin permissions in managed groups and automatically clean up if the bot is removed.

```mermaid
flowchart TD
    Update["my_chat_member update (non-private chat)"] --> Status{"New status?"}
    Status -->|left / banned| Removed{"Managed group?"}
    Removed -->|Yes| AutoUnreg["Auto-unregister (keep members) + owner DM gallery:group-removed-owner-dm"]
    Removed -->|No| Ignore1["No-op"]
    Status -->|member / admin / creator| Managed{"Managed group?"}
    Managed -->|No| Setup["Send setup permissions guide (gallery:group-setup-permissions)"]
    Managed -->|Yes| Downgraded{"Was healthy, now missing invite/restrict?"}
    Downgraded -->|Yes| Alert["Group notice (gallery:group-functionality-compromised)\n+ Owner DM (gallery:group-functionality-compromised-owner-dm)"]
    Downgraded -->|No| Warn["Check group settings -> gallery:group-settings-warnings if issues"]
```

| Field | Details |
|---|---|
| **Triggers** | `my_chat_member` Telegram updates |
| **Side Effects** | Sends group/owner DM warnings; on bot removal, calls `GroupUnregistration.UnregisterGroup(..., CreatorResetKeepMembers)` and notifies owner |
| **Gallery Views** | `gallery:group-setup-permissions`, `gallery:group-functionality-compromised`, `gallery:group-functionality-compromised-owner-dm`, `gallery:group-settings-warnings`, `gallery:group-removed-owner-dm` |
| **Entry Points** | `internal/transport/telegram/bot/groups_membership.go` (`onMyChatMemberUpdated`), `internal/transport/telegram/bot/groups_capabilities.go` |

---

## 11. User & Creator Feedback (`/report`)

Both viewers and creators can submit feedback inline (`/report <message>`) or interactively (`/report` or tapping **Send feedback** from `/info`). Submissions are validated, rate-limited per user, tagged with the submitter's role, persisted in Redis, exported via `/info`, permanently deleted on `/reset` (including for feedback-only users), purged automatically 90 days after resolution, and inspected periodically by operators via `imsub admin reports`.

```mermaid
flowchart TD
    Cmd["/report [message] or report:open"] --> HasMsg{"Inline message?"}
    HasMsg -->|Yes| Submit["FeedbackUseCase.Submit"]
    HasMsg -->|No| RateCheck{"Already rate-limited?"}
    RateCheck -->|Yes| Limit["gallery:report-rate-limited"]
    RateCheck -->|No| Arm["Set 10m pending key -> gallery:report-prompt"]
    Arm -->|Cancel| Cancel["report:cancel -> gallery:report-cancelled"]
    Arm -->|Next DM text| Consume["ConsumePending -> FeedbackUseCase.Submit"]
    Submit -->|submitted| Saved["Persist imsub:report:<id> -> gallery:report-saved"]
    Submit -->|empty| Empty["Re-arm -> gallery:report-empty"]
    Submit -->|too_long| TooLong["Re-arm -> gallery:report-too-long"]
    Submit -->|rate_limited| Limit
```

| Field | Details |
|---|---|
| **Triggers** | `/report`, callbacks `report:open`, `report:cancel`, next private message while pending |
| **Side Effects** | Writes `imsub:reports:seq`, `imsub:report:<id>`, `imsub:reports`, `imsub:reports:open`, `imsub:reports:resolved`, `imsub:user:reports:<uid>`; ephemeral TTL keys `imsub:report_pending:<uid>` and `imsub:report_rate:<uid>`; increments `imsub_feedback_reports_total` and updates `imsub_feedback_reports_open` |
| **Gallery Views** | `gallery:report-prompt`, `gallery:report-saved`, `gallery:report-cancelled`, `gallery:report-empty`, `gallery:report-too-long`, `gallery:report-rate-limited`, `gallery:report-error` |
| **Entry Points** | `internal/transport/telegram/bot/report.go`, `internal/usecase/feedback.go`, `internal/adapter/redis/feedback.go`, `internal/app/admin.go` (`imsub admin reports`) |
