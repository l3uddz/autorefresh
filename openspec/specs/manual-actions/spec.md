# manual-actions Specification

## Purpose

Define what the manual actions of the dashboard ask Plex and do to the state of an item, and how they share the servers and the items with scheduled runs, other jobs, and shutdown.

## Requirements

### Requirement: Actions act only on known items

An item action SHALL act only on a configured server and on an item that autorefresh knows: an item in the cache, or an item that has only history, such as an item on the Fixed tab. It SHALL refuse an unknown server or an unknown item before any Plex request. Stop and resume SHALL also refuse an item that is not in the cache.

#### Scenario: Unknown item

- **WHEN** the user refreshes an item that has no cache row and no history
- **THEN** autorefresh refuses the action as not found and sends no request to Plex

#### Scenario: Item with only history

- **GIVEN** an item that has history but no cache row
- **WHEN** the user refreshes it
- **THEN** autorefresh sends the refresh and records a manual request event from the last snapshot of the item
- **AND** it creates no cache row, runs no fix match, and runs no check after the request

#### Scenario: Stop an item with only history

- **WHEN** the user stops an item that has history but no cache row
- **THEN** autorefresh refuses the action as not cached

### Requirement: Refresh now sends and records one refresh

When the user refreshes one item and no fix match applies, autorefresh SHALL send one refresh request for that item to Plex at once and record it with the source manual. For a cached item, a request that Plex accepts SHALL count as an attempt and a refresh, and a failed request SHALL count only as an attempt. The next wait SHALL follow the backoff rule of the `refresh-runs` capability. A 404 of a cached item SHALL remove the item instead.

#### Scenario: Refresh a cached item

- **WHEN** the user refreshes a cached item that is neither unmatched nor a mismatched movie
- **THEN** Plex gets one refresh request for that item
- **AND** the item has one more attempt and one more refresh, and its history has an accepted manual request

#### Scenario: Plex rejects the refresh

- **WHEN** Plex answers the refresh of a cached item with an error other than 404
- **THEN** autorefresh records a failed manual request and the action fails with that error
- **AND** the item has one more attempt, the same number of refreshes, and a new wait of the same length

#### Scenario: Attempt time

- **WHEN** the user refreshes a cached item
- **THEN** its attempt time is the time just before autorefresh sends the request, not the time of the answer

#### Scenario: Plex no longer has the item

- **WHEN** Plex answers the refresh of a cached item with 404
- **THEN** autorefresh records the item as gone instead of a request event, removes its cache row, and the action fails as not found

#### Scenario: Plex no longer has an item with only history

- **GIVEN** an item that has history but no cache row
- **WHEN** Plex answers its refresh with 404
- **THEN** autorefresh records a failed manual request event and no gone event, and the action fails as not found

### Requirement: Refresh now runs the automatic fix match first

When refreshing an unmatched cached item with `unmatched` not ignored, autorefresh SHALL read the item from Plex first. If Plex already matched it, autorefresh SHALL skip automatic fix match and send a plain refresh. Otherwise it SHALL run automatic fix match with those paths and record the decision, even before the first refresh, applying any picked candidate and following it up, or sending a plain refresh.

#### Scenario: The decision picks a candidate

- **GIVEN** an unmatched cached item whose folder ID finds one candidate
- **WHEN** the user refreshes it
- **THEN** Plex gets the match request and then a refresh request
- **AND** the history has an automatic decision that belongs to no run and an accepted manual match request
- **AND** the action reports the applied match

#### Scenario: Already matched in Plex before refresh

- **GIVEN** a cached item whose stored reasons include `unmatched`, but Plex already shows it as matched
- **WHEN** the user refreshes it
- **THEN** autorefresh runs no match search, records no match decision, and sends only the plain refresh

#### Scenario: Unmatched is ignored

- **GIVEN** `unmatched` is in `ignore-reasons`
- **WHEN** the user refreshes an unmatched item
- **THEN** autorefresh runs no match search, records no decision, and sends only the refresh

### Requirement: Refresh now falls back to a plain refresh

When the fix match search of Refresh now fails, also when it runs out of its 45 s limit, autorefresh SHALL record a failed decision and still send the plain refresh. When the action ends during the search, autorefresh SHALL send nothing and record nothing.

#### Scenario: Search fails

- **WHEN** the match search of Refresh now fails because the server is unavailable
- **THEN** the history has a failed decision and Plex still gets the refresh

#### Scenario: Slow search

- **WHEN** the match search takes longer than 45 s
- **THEN** autorefresh stops the search, records a failed decision, and sends the plain refresh

#### Scenario: Action ends during the search

- **WHEN** the action is cancelled while the search runs
- **THEN** autorefresh sends no request and records no event, and the action fails as cancelled

#### Scenario: Item gone during the search

- **WHEN** Plex answers a search request with 404
- **THEN** autorefresh records no decision, and the refresh after it records the item as gone once

### Requirement: Refresh now keeps a match that the item got meanwhile

Just before it applies a picked match after searching, autorefresh SHALL read the item from Plex again. It SHALL apply the match only when Plex still has an unmatched item unmatched, or still shows a mismatched movie with the same match, the same file IDs, and IDs that disagree with its paths. Otherwise, also when Plex cannot answer, it SHALL send only the plain refresh, because a library read or user action can change the match during the search.

#### Scenario: Matched during the search

- **WHEN** Plex shows the item as matched just before the match
- **THEN** autorefresh sends only the refresh and the action reports no applied match

#### Scenario: Match state unknown

- **WHEN** the read just before the match fails
- **THEN** autorefresh sends no match and sends only the refresh

#### Scenario: Mismatched movie got another match during the search

- **GIVEN** a mismatched movie matched to `plex://movie/200` at the first read
- **WHEN** Plex shows `plex://movie/300` just before the match, whose IDs also disagree with the path
- **THEN** autorefresh sends only the refresh and the action reports no applied match

#### Scenario: Mismatched movie no longer disagrees just before the match

- **GIVEN** a mismatched movie matched to `plex://movie/200` at the first read
- **WHEN** Plex still shows `plex://movie/200` just before the match, but now lists an external ID that agrees with the path, or none that can be compared
- **THEN** autorefresh sends only the refresh and the action reports no applied match

#### Scenario: File IDs of a mismatched movie changed during the search

- **GIVEN** a mismatched movie whose file named `{tmdb-100}` at the first read
- **WHEN** Plex still shows the same match just before the match, but the file now names `{tmdb-300}`
- **THEN** autorefresh sends only the refresh, logs `Skipped fix match` with the reason `paths changed`, and the action reports no applied match

### Requirement: Check after a manual request

After Plex accepts a manual refresh of a cached item, also the refresh after a match, autorefresh SHALL check that one item. It SHALL wait 1 s, 2 s, and 4 s before up to three metadata reads of the item. Each check SHALL save the reasons that Plex shows, unless a newer write yields it (see below) or Plex shows another GUID than the chosen match. The checks SHALL end at the first check that completes the item or finds it gone. The action SHALL report whether a check saved the current reasons.

#### Scenario: Check completes the item

- **WHEN** the second check finds the item complete
- **THEN** autorefresh removes its cache row, records a completed event, and makes no third check

#### Scenario: Reasons remain

- **WHEN** each check still finds a missing summary
- **THEN** autorefresh makes three checks and the cache row keeps only the reasons that Plex shows

#### Scenario: Check finds the item gone

- **WHEN** Plex answers a check with 404, and Plex did not merge the item after a match (see `fix-match`)
- **THEN** autorefresh removes the cache row and records a manual gone event without an action

#### Scenario: A run removed the row meanwhile

- **WHEN** a run completes or removes the item during a wait
- **THEN** the checks end without a request to Plex and without a warning, and the action reports the reasons as current

### Requirement: A failed check does not fail the action

Plex accepted the request, so a failed check SHALL NOT fail the action. Autorefresh SHALL log the failure and make the next check. An unavailable server or the end of the action SHALL end the checks.

#### Scenario: Check fails

- **WHEN** each check fails with an error other than an unavailable server
- **THEN** autorefresh makes three checks, keeps the accepted request and the cached reasons, and the action succeeds

#### Scenario: Server unavailable during the checks

- **WHEN** the first check finds the server unavailable
- **THEN** autorefresh makes no further check and the action succeeds and reports that no check saved the reasons

### Requirement: Apply a chosen candidate

The user SHALL be able to apply a chosen candidate, given by its Plex GUID, name, and year, to any known item, also to a matched item or an item on the Fixed tab, to correct a wrong match. Autorefresh SHALL send the match to Plex and record a manual match request with that target. After Plex accepts the match, it SHALL send a refresh of the item and then check a cached item as after a manual request.

#### Scenario: Match completes the item

- **WHEN** Plex accepts the match and a check then finds the item complete
- **THEN** Plex got the match and then the refresh, the item has two more attempts, and the cache row is removed
- **AND** the completed event is credited to the refresh after the match, so the item shows as fixed by match

#### Scenario: Plex rejects the match

- **WHEN** Plex answers the match with an error
- **THEN** the action fails, and autorefresh sends no refresh and makes no check

#### Scenario: Refresh after the match finds the item gone

- **WHEN** Plex answers the refresh after an accepted match with 404, the item had a cache row when the action started, and Plex did not merge it (see `fix-match`)
- **THEN** autorefresh records the item as gone by that refresh, makes no check, and the match action succeeds

#### Scenario: Refresh after the match of an item with only history answers 404

- **GIVEN** an item that has history but no cache row
- **WHEN** Plex accepts the match and answers the refresh after it with 404
- **THEN** autorefresh records a failed manual refresh request event and no gone event, makes no check, and the match action succeeds

#### Scenario: Server unavailable after the match

- **WHEN** the refresh after an accepted match finds the server unavailable
- **THEN** autorefresh makes no check and the match action succeeds

#### Scenario: Plex merged the item after the match

- **WHEN** Plex answers the refresh after an accepted match with 404, and Plex merged the cached item into another item with the chosen GUID
- **THEN** autorefresh records the item as fixed by the match and merged, makes no check, and the match action succeeds

### Requirement: Manual match search

The match search SHALL list Plex match candidates for a known item and SHALL record nothing in the history. Without typed text, it SHALL search the item title without a year, and each ID in its folder paths, or in its file paths when Plex gives no folder. With `tmdb-token` set and no TMDB ID in these paths, it SHALL also search each TMDB ID that TMDB gives for an IMDb ID, or for a TVDB ID of a show. It SHALL also return the folder IDs with links, the locations, and the files.

#### Scenario: Opening searches

- **GIVEN** a movie whose folder holds `{imdb-tt123}` and a set `tmdb-token`
- **WHEN** the user opens the match search
- **THEN** Plex gets a title search, a search for `imdb-tt123`, and a search for the TMDB ID that TMDB gives for it

#### Scenario: Folder and file with different IDs

- **GIVEN** an item whose folder holds `{imdb-tt123}` and whose file holds `{tmdb-9}`
- **WHEN** the user opens the match search
- **THEN** Plex gets no search for `tmdb-9`, and the answer still lists the folder and the file

#### Scenario: Item with only history

- **WHEN** the search translates an ID with TMDB for an item that has no cache row
- **THEN** autorefresh caches no TMDB ID, also when a run adds the cache row during the search

### Requirement: Typed match search

When the user types a search, autorefresh SHALL run only that one search. Text in an ID form, such as `imdb-tt123`, `tvdb-31207`, or `tmdb-48213`, SHALL search that ID. Other text SHALL search that title with the typed year, if one is given.

#### Scenario: Typed ID

- **WHEN** the user searches for `imdb-tt123`
- **THEN** Plex gets one ID search for `imdb-tt123` and the history gets no event

#### Scenario: Typed title and year

- **WHEN** the user searches for a title with a year
- **THEN** Plex gets one title search with that year

### Requirement: Match search failures

A failed Plex search SHALL show as failed in the result while the other searches stay. A failed TMDB request SHALL mark the result as TMDB failed and keep the Plex results. A 404 answer of Plex, an unavailable server, or the end of the action SHALL fail the whole search.

#### Scenario: TMDB fails

- **WHEN** TMDB fails while the opening searches translate a folder ID
- **THEN** the result keeps the Plex searches and says that TMDB failed

#### Scenario: Plex no longer has the item

- **WHEN** Plex answers a search with 404
- **THEN** the search fails as not found

### Requirement: Episode-number check

On request, autorefresh SHALL compare the regular episode numbers that Plex has for a known show with a TMDB series given by its numeric ID, by the rules of `fix-match`. It SHALL return whether they match, the matching episode count, the confirming episode group, the first season that differs with its missing and extra numbers, and each compared season. It SHALL write nothing to the store.

#### Scenario: Numbers match

- **WHEN** season 1 has episodes 1 and 2 in Plex and in TMDB
- **THEN** the check reports a match of 2 episodes with season 1 and both lists

#### Scenario: Numbers differ

- **WHEN** Plex has episodes 1 and 2 and TMDB has 1, 3, and 4
- **THEN** the check reports no match, with 3 and 4 missing and 2 extra in season 1

#### Scenario: Not a show or no TMDB

- **WHEN** the item is a movie, or `tmdb-token` is not set
- **THEN** autorefresh refuses the check without a request to Plex or TMDB

#### Scenario: TMDB fails

- **WHEN** a TMDB request of the check that is not an episode group request fails
- **THEN** the check fails with the TMDB error

#### Scenario: Episode group request rejected

- **WHEN** an episode group request of the check answers 401, or still answers 429 after the TMDB retries
- **THEN** the check fails with the TMDB error

#### Scenario: One episode group fails

- **WHEN** the season read of one episode group of the check answers 500
- **THEN** autorefresh logs a warning, tries the next group, and the check does not fail

#### Scenario: Episode group list fails

- **WHEN** the episode group list of the check answers 500
- **THEN** autorefresh logs a warning, the check does not fail, and it reports the result of the default seasons

#### Scenario: Episode group budget runs out

- **WHEN** the 15 second budget of the episode groups ends before a group confirms
- **THEN** the check does not fail and reports the result of the default seasons

### Requirement: Stop trying and resume

Stop SHALL mark a cached item as stopped and record a manual stopped event. Resume SHALL clear the mark and record a manual resumed event. A request that does not change the state SHALL record nothing and report no change. Runs SHALL skip a stopped item. A manual refresh or match SHALL keep the item stopped.

#### Scenario: Stop an item

- **WHEN** the user stops an item that is not stopped
- **THEN** the item is stopped, the history has a stopped event, and the action reports a change

#### Scenario: Stop a stopped item

- **WHEN** the user stops an item that is already stopped
- **THEN** autorefresh records nothing and reports no change

#### Scenario: Match of a stopped item

- **GIVEN** a stopped item
- **WHEN** a run reaches it and the user then applies a match
- **THEN** the run skips it, the match is sent and recorded, and the item stays stopped

### Requirement: Bulk stop and resume

Bulk stop and resume SHALL change the selected items of one server one after another. They SHALL report the number of changed items and each skipped item with its reason: `busy`, `not-cached`, `unchanged`, or `timeout`. When the 30 s limit of the action runs out, the remaining items SHALL be skipped with `timeout`.

#### Scenario: Mixed items

- **WHEN** the user resumes six items, of which one changes, one is locked, one is not cached, one is not stopped, and the limit runs out on the fifth
- **THEN** the answer counts one change and skips the others as `busy`, `not-cached`, `unchanged`, `timeout`, and `timeout`
- **AND** autorefresh does not try the sixth item

### Requirement: Run now

Run now SHALL start a run of all servers, or of one server, that works as a scheduled run of `refresh-runs` and records the source manual. With full set, the run SHALL read every library fully, also when its full read is not due. A run of one server SHALL NOT remove the cache or the stopped state of the other configured servers. Its history retention SHALL still remove the old events and runs of every server. The action SHALL return the run ID of each server at once.

#### Scenario: Full run

- **WHEN** the user starts Run now with full set
- **THEN** each library gets a full listing, also when its full read is not due

#### Scenario: One server

- **GIVEN** two configured servers
- **WHEN** the user starts Run now for one server
- **THEN** the other server keeps its items and stopped state

#### Scenario: Retention of one-server run

- **GIVEN** two configured servers, each with an event older than `history-retention`
- **WHEN** the user starts Run now for one server
- **THEN** the old events of both servers are removed

#### Scenario: The run cannot start

- **WHEN** recording the start of the run fails
- **THEN** the action fails and a later Run now can start

### Requirement: Background jobs

Run now and bulk refresh SHALL run as background jobs. The action SHALL answer when the job starts, not when it ends. A job SHALL keep running when the browser leaves, and SHALL have no time limit. Only cancellation or shutdown SHALL stop it early.

#### Scenario: Browser closes

- **WHEN** the user starts a bulk refresh and closes the browser
- **THEN** the job keeps working through its items

### Requirement: Bulk refresh

Bulk refresh SHALL refresh the selected items of one server in a background job with its own run record of the kind bulk refresh and the source manual. It SHALL handle each item in the order of the selection as Refresh now does, with the same code: the automatic fix match decision of an item that Refresh now matches, the match of a pick with its follow-up refresh and checks, or else a refresh with its checks. It SHALL record each request and decision as Refresh now does, count an item that its checks or a merge complete as completed for the bulk run, and wait `refresh-delay` after an item that sent a request before the next cached item. It SHALL also refresh an item whose only reasons are ignored. Because the job holds the run lock for its whole length, a long bulk refresh SHALL refuse Run now and skip scheduled starts until it ends.

#### Scenario: Ignored reason

- **GIVEN** `no-summary` is in `ignore-reasons`
- **WHEN** the user bulk refreshes an item whose only reason is a missing summary
- **THEN** Plex gets the refresh and the item result is `accepted`

#### Scenario: Unmatched movie

- **WHEN** the user bulk refreshes an unmatched movie whose path ID search picks one candidate
- **THEN** Plex gets the match and a follow-up refresh, the checks read the item, and the item result is `accepted`

#### Scenario: Canceled during the search

- **WHEN** the job ends during the fix match search of an item
- **THEN** Plex gets no request for it and the item keeps `not-reached`

#### Scenario: Pacing

- **WHEN** a bulk refresh sends a request for an item and the next item is cached
- **THEN** the job waits `refresh-delay` before the next item

### Requirement: Bulk refresh checks each item again

Before it handles each item that was cached when the job started, a bulk refresh SHALL wait for the item lock and read the item again. It SHALL skip the item without a request when it is no longer cached or was never cached, when it is stopped, or when its attempt count changed since the job started. It SHALL hold the item lock until the follow-up of the item ends, so the match of the item does not make its own follow-up refresh a change.

#### Scenario: Item refreshed by hand during the job

- **WHEN** the user refreshes a selected item before the job reaches it
- **THEN** the job skips that item with the result `changed`

#### Scenario: Unknown item

- **WHEN** a selected key has no cache row and no history
- **THEN** the job sends no request for it and stores the result `not-cached`

### Requirement: Result of each bulk item

A bulk refresh SHALL store one result for each selected item: `accepted`, `failed` with the error, `gone`, `stopped`, `changed`, `not-cached`, or `not-reached`. The result SHALL be the answer to the first request of the item, the match or the refresh. A 404 answer or another failed request SHALL not end the job. An unavailable server, a store failure, or the end of the job SHALL end it, also in the follow-up of a request that Plex accepted, and the items that it did not reach SHALL keep `not-reached`.

#### Scenario: Server unavailable

- **WHEN** the first request of an item finds the server unavailable
- **THEN** that item is `failed`, the job ends as failed, and the later items are `not-reached`

#### Scenario: Server unavailable after an accepted match

- **WHEN** Plex accepts the match of an item and its follow-up refresh finds the server unavailable
- **THEN** that item is `accepted`, the run counts the failed refresh, the job ends as failed, and the later items are `not-reached`

#### Scenario: Recording fails

- **WHEN** the store cannot record the first request of an item that Plex answered
- **THEN** that item is `failed` with the error `recording failed` and the job ends as failed

### Requirement: Cancel a job

The user SHALL be able to cancel the running Run now or bulk refresh by any of its run IDs. The job SHALL stop and its run SHALL end as canceled. A request that is in flight SHALL still be recorded. Cancel SHALL refuse a scheduled run and a job that is not running as no such job.

#### Scenario: Cancel a bulk refresh

- **GIVEN** a bulk refresh of two items whose first request waits for Plex
- **WHEN** the user cancels it
- **THEN** the run ends as canceled, the first item is `failed` with its attempt recorded, and the second is `not-reached`

#### Scenario: Cancel a scheduled run

- **WHEN** the user cancels the ID of a scheduled run
- **THEN** autorefresh refuses it as no such job and the run goes on

### Requirement: One run at a time

Scheduled runs, Run now, and bulk refresh SHALL share one run lock, so only one of them works at a time. Run now or bulk refresh SHALL be refused as "a run is busy" while one of them works, and SHALL then write no run record. A scheduled start SHALL be skipped with a warning while one of them works.

#### Scenario: Run now during a bulk refresh

- **WHEN** the user starts Run now while a bulk refresh works
- **THEN** autorefresh refuses it as "a run is busy"

#### Scenario: Scheduled start during a manual job

- **WHEN** the schedule fires while a scheduled run, a manual scan, or a bulk refresh still works
- **THEN** autorefresh starts no second run and logs `Skipped scheduled start, a run is busy` at warn level

### Requirement: Item locks

Each item of a server SHALL have one lock, which runs, bulk refreshes, and the item actions refresh, apply match, stop, and resume share. Autorefresh SHALL hold it from the start of an item action to the end of its checks. An item action SHALL be refused as item busy when the item is locked. A run SHALL wait for the lock, read the item again, and skip it when it is gone, stopped, or has a new attempt.

#### Scenario: Manual action while a run handles the item

- **WHEN** the user refreshes an item whose lock a run or another action holds
- **THEN** autorefresh refuses the action as item busy and sends nothing

#### Scenario: Manual refresh in the same second as the batch

- **GIVEN** a run loaded an item into its batch
- **WHEN** the user refreshes the item before the run reaches it, also in the same second
- **THEN** the run skips the item and adds no attempt

#### Scenario: Read-only actions

- **WHEN** the user runs a match search, a preview, or an episode check
- **THEN** autorefresh takes no item lock, so a run or another action on the item goes on

### Requirement: A library read keeps a manual result

When Refresh now completes an item or finds it gone while a run reads the library of the item after it listed the item, the read SHALL NOT add the item back, and the run SHALL send no request for it. A later read that lists the item as incomplete SHALL add it again.

#### Scenario: Refresh now during a read

- **WHEN** Refresh now completes an item after the run listed it as incomplete
- **THEN** the run leaves the cache row out and sends no request for the item

### Requirement: Time limits of item actions

Refresh now SHALL have 90 s in all, with 45 s for its fix match search. The match search, the preview, and the episode check SHALL have 45 s each. Apply match, stop, resume, and bulk stop and resume SHALL have 30 s. An action that runs out of time SHALL fail as timed out, except in the cases of the next requirement. When the browser leaves, the action SHALL end. A request that Plex accepted SHALL still be recorded.

#### Scenario: Request ends after Plex accepted the refresh

- **WHEN** the dashboard is forced to close the connection after Plex accepted the refresh but before it was recorded
- **THEN** autorefresh still records the accepted manual request

### Requirement: Time limits after the work started

Refresh now and Apply match SHALL succeed when their time ends after Plex accepted their refresh or match, also during the follow-up refresh or checks of a match. Bulk stop and resume SHALL succeed when their time ends after they started on the items, and SHALL skip the remaining items with `timeout`. When their time ends while they still read the matching items, they SHALL fail as timed out.

#### Scenario: Time ends during the checks of Refresh now

- **WHEN** Plex accepted the refresh of a cached item and the 90 s end during the checks after it
- **THEN** the action succeeds and reports the refresh

#### Scenario: Time ends after an accepted match

- **WHEN** Plex accepted the match of Apply match, or the automatic match of Refresh now, and the time ends during the follow-up refresh or checks
- **THEN** the action succeeds, and Apply match answers `200` with `{"accepted":true}`

#### Scenario: Time ends during bulk stop

- **WHEN** the 30 s of a bulk stop end after it changed some items
- **THEN** the action succeeds and skips the remaining items with `timeout`

#### Scenario: Time ends while bulk stop finds its items

- **WHEN** the 30 s of a bulk stop of all matching items end before it has read the matching items
- **THEN** the action fails as timed out

### Requirement: Shutdown drains manual work

On SIGINT or SIGTERM, autorefresh SHALL stop the dashboard first, then cancel the scheduled run and wait for it. It SHALL then refuse new jobs and cancels as shutting down, cancel the running job, and wait for it. Then it SHALL refuse new item actions as shutting down and wait for the admitted ones before it closes the store.

#### Scenario: Shutdown during a manual refresh

- **GIVEN** a manual refresh that Plex accepted and that is not recorded yet
- **WHEN** autorefresh shuts down
- **THEN** a new item action is refused as shutting down
- **AND** the store closes only after the accepted request is recorded

### Requirement: A check saves a wrong match

Each metadata read of a check of a movie SHALL ask for its external IDs with `includeGuids=1`. The check SHALL save `mismatched` by the rules of a library read: it sets or clears the reason when a source can be compared, clears it for a confirmed match, and keeps the earlier value when the paths name IDs that no source can compare. The check SHALL send no extra request for this.

#### Scenario: A manual match corrects a wrong match

- **GIVEN** a cached movie whose only reason is `mismatched`, with a path that names `{tmdb-100}`
- **WHEN** the user applies a candidate and the first check reads `tmdb://100` among the external IDs
- **THEN** autorefresh removes the row, records a completed event, and makes no second check

#### Scenario: A refresh keeps a wrong match

- **GIVEN** a cached movie with the reasons `mismatched` and `no-summary`
- **WHEN** the fix match search of a manual refresh finds no candidate, and the plain refresh and its checks find a summary but Plex still lists `tmdb://200` for a path that names `{tmdb-100}`
- **THEN** the row keeps only `mismatched`

#### Scenario: A check cannot compare

- **GIVEN** a cached movie with the reason `mismatched`
- **WHEN** a check reads the movie without an external ID of any path source
- **THEN** the row keeps `mismatched`

#### Scenario: A check honours a confirmation

- **GIVEN** a cached movie whose only reason is `mismatched`, matched to `plex://movie/50f4`, and a confirmation of `plex://movie/50f4` with its path IDs
- **WHEN** a check reads the movie with that GUID, the same path IDs, and an IMDb ID that differs from the path
- **THEN** autorefresh removes the row and records a completed event

#### Scenario: A check that cannot compare honours a confirmation

- **GIVEN** a cached movie whose only reason is `mismatched`, with a path that names `{tmdb-100}`
- **WHEN** the user applies a candidate, and the check reads its GUID with only `imdb://tt1` among the external IDs
- **THEN** autorefresh saves a confirmation of the candidate with `tmdb-100`, removes the row, and records a completed event

### Requirement: A check yields to another write

A check SHALL save nothing, also for a 404, when a pruning ran since its metadata read began, or another write attempt for the item, outside the attempts of the action, was live at or after that start. Only an earlier refresh that Plex accepted before the action began SHALL NOT stop it. On a yield, the checks SHALL end, the item SHALL get a hold, and the action SHALL report the reasons as not current. A hold SHALL NOT stop a check, and a check SHALL NOT delete a hold.

#### Scenario: Newer write from another process

- **GIVEN** Plex accepted a manual refresh of item `a`
- **WHEN** another autorefresh process saves a write attempt for `a` before the first check
- **THEN** the check saves nothing, the checks end, `a` gets a hold, and the action reports the reasons as not current

#### Scenario: Check finds the item gone after another write

- **WHEN** another process saved a write attempt for `a` after the request, and the check gets a 404
- **THEN** the check keeps the row of `a`, and `a` gets a hold

#### Scenario: Check of a held item

- **GIVEN** item `a` has a hold, and no attempt for it is live
- **WHEN** the user clicks Refresh now on `a`, and the check finds `a` still missing a summary
- **THEN** the check saves the reasons, and the hold of `a` stays until a full read of its library

#### Scenario: Library removed during the check

- **WHEN** another process removes the library of `a` while a check of `a` waits for Plex
- **THEN** the check saves nothing, adds no hold, and the checks end

#### Scenario: Earlier match of another process

- **GIVEN** another process saved a match attempt for `a` before the user applied a match to `a`
- **WHEN** a check of the user's match shows its GUID with complete metadata
- **THEN** the check saves nothing, and `a` gets a hold

#### Scenario: Competing attempt ends during the check

- **WHEN** another write attempt for `a` is live when a check starts its metadata read, and ends before the check saves
- **THEN** the check saves nothing, and `a` gets a hold

#### Scenario: Earlier accepted match

- **GIVEN** Plex accepted a Fix match of `a` five minutes ago
- **WHEN** the user clicks Refresh now on `a`, and the check shows complete metadata
- **THEN** the check saves nothing, `a` gets a hold and shows as `waiting`, and the next full read of its library settles `a`

#### Scenario: Earlier accepted refresh

- **GIVEN** Plex accepted a Refresh now of `a` five minutes ago
- **WHEN** the user applies a match to `a`, and a check shows the GUID of the match with complete metadata
- **THEN** the check moves `a` to Fixed

### Requirement: A check yields when its own attempts ended

A check SHALL save nothing, also for a 404, and SHALL add a hold when no write attempt of its action is live at the save, because a read may then have applied a newer listing of the item. The checks SHALL end, and the action SHALL report the reasons as not current.

#### Scenario: Check after the end of its attempt

- **GIVEN** a server with a `timeout` so long that a check waits past the end of the attempt of its refresh
- **WHEN** the check saves after that end
- **THEN** it saves nothing, `a` gets a hold, and the next full read reconciles `a`

#### Scenario: Incremental read that does not list the item

- **GIVEN** Plex accepted a Refresh now of movie `a`, then the movie was deleted, and the attempt of the refresh is still live
- **WHEN** the check gets a 404, and an incremental read that does not list `a` is applied before the check saves
- **THEN** the check records `a` as gone

### Requirement: Refresh now runs the automatic fix match for a mismatched movie

When refreshing a cached movie with the reason `mismatched` and `mismatched` not ignored, autorefresh SHALL read the movie from Plex first. If Plex shows it without a GUID or no longer mismatched, it SHALL send a plain refresh without a search. Otherwise it SHALL run automatic fix match with those paths, record the decision, and apply and follow up a pick whose GUID differs from the current match. A decision without such a pick SHALL give a plain refresh.

#### Scenario: Mismatched movie with a pick

- **GIVEN** a cached movie with the reason `mismatched`, matched to `plex://movie/200`, whose path names `{tmdb-100}`
- **AND** the search of `tmdb-100` finds one candidate, `plex://movie/100`
- **WHEN** the user refreshes it
- **THEN** Plex gets the match request to `plex://movie/100` and then a refresh request
- **AND** the history has an automatic decision that belongs to no run and an accepted manual match request
- **AND** the action reports the applied match

#### Scenario: Pick is the current match

- **GIVEN** a cached movie with the reason `mismatched`, matched to `plex://movie/100`
- **WHEN** the user refreshes it and the decision picks `plex://movie/100`
- **THEN** autorefresh records the decision, saves a confirmation of `plex://movie/100` with the searched path IDs, logs `Skipped fix match` with the reason `already matched`, and sends only the plain refresh
- **AND** when `mismatched` was its only reason, the check after the refresh removes the row and records a completed event

#### Scenario: No pick

- **GIVEN** a cached movie with the reason `mismatched` whose folder ID searches find two different candidates
- **WHEN** the user refreshes it
- **THEN** autorefresh records the decision with its conflict, saves no confirmation, and sends only the plain refresh

#### Scenario: Movie no longer mismatched in Plex

- **GIVEN** a cached movie with the stored reason `mismatched`, but Plex now lists an external ID that agrees with its path
- **WHEN** the user refreshes it
- **THEN** autorefresh runs no match search, records no match decision, and sends only the plain refresh

#### Scenario: Mismatched is ignored

- **GIVEN** `mismatched` is in `ignore-reasons`
- **WHEN** the user refreshes a movie with the reason `mismatched`
- **THEN** autorefresh runs no match search, records no decision, and sends only the refresh

#### Scenario: A check confirms the fix

- **GIVEN** Plex accepted the match of a mismatched movie whose only reason is `mismatched`
- **WHEN** a check shows the GUID of the pick and an external ID that agrees with the path
- **THEN** autorefresh removes the row and records a completed event

### Requirement: Confirmation of a match

Autorefresh SHALL save a confirmation of a movie, the GUID of its match and its sorted path IDs, when Refresh now picks the current match of a mismatched movie, or when a check after an accepted match reads the GUID of that match. A movie keeps one confirmation, which a newer one replaces. It SHALL outlive the cache row of the movie, go with its library, and send no Plex or TMDB request.

#### Scenario: Refresh now confirms the current match

- **GIVEN** a mismatched movie matched to `plex://movie/50f4` whose path names `{imdb-tt13444014}`
- **WHEN** the search of `imdb-tt13444014` in Refresh now finds `plex://movie/50f4`
- **THEN** autorefresh saves a confirmation of `plex://movie/50f4` with `imdb-tt13444014`

#### Scenario: A hand match to the current match

- **GIVEN** a mismatched movie matched to `plex://movie/50f4`
- **WHEN** the user applies the candidate `plex://movie/50f4` in Fix match, and a check reads that GUID
- **THEN** autorefresh saves a confirmation of `plex://movie/50f4` with the path IDs that the check read

#### Scenario: Path ID unknown to Plex and TMDB

- **GIVEN** a mismatched movie whose path names `{imdb-tt2326834}`, which neither Plex nor TMDB knows
- **WHEN** the user refreshes it, and the decision has no pick
- **THEN** autorefresh saves no confirmation, and the movie keeps `mismatched`
- **WHEN** the user then applies a candidate in the Fix match dialog, and a check reads its GUID
- **THEN** autorefresh saves a confirmation, and the movie no longer has `mismatched`

#### Scenario: Fixed movie stays fixed

- **GIVEN** a confirmed movie that a check moved to Fixed
- **WHEN** a later read lists it with the same GUID and path IDs
- **THEN** the read adds no row for it

#### Scenario: Check without the GUID of the match

- **WHEN** a check after an accepted match reads another GUID
- **THEN** autorefresh saves no confirmation
