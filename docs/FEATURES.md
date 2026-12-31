# Feature chronology — ntnx-topo

What this file is for: a plain-language history of what the tool can do, in the order the
capabilities landed. Read it to answer "when did this feature appear, and what came before it?"
without digging through commits. For *why* a design looks the way it does, read
[DECISIONS.md](DECISIONS.md); for the current state of play, [AI_HANDOFF.md](AI_HANDOFF.md).

**Rule going forward:** one line per feature, appended to the end of the relevant phase, newest
last. Never reorder or rewrite earlier entries — if something was later fixed or reversed, add a
new entry saying so. Start a new dated phase when the work moves to a different area.

A note on dates: the whole pre-existing tree was imported in a single commit series on
**2026-09-10**, so git dates do not separate the early phases. The phases below are ordered from
the completed-work log in [AI_HANDOFF.md](AI_HANDOFF.md); only the last four phases have dates
the sources actually confirm (phases 7 through 10).

---

## Phase 1 — Two-pane dashboard and first-run setup (pre-2026-09-10)

1. The dashboard opens as two side-by-side panes, Inventory on the left and Topology on the
   right, with a divider you can drag with the mouse to give either pane more room.
2. You can drive the inventory entirely from the keyboard: arrows or `k`/`j` to move, `←`/`→` to
   collapse and expand a PC, `r` to refresh, `q` to quit.
3. Fix to the above: the screen no longer scrolls away during polling. The setup wizard and the
   dashboard now share one program, API trace output goes to `ntnx-topo.log` instead of the
   terminal, and the view is clipped to the window size.

## Phase 2 — Finding your clusters, and coping with older Prism versions (pre-2026-09-10)

4. Point the tool at one or more Prism Centrals and it discovers them plus every Prism Element
   they manage; if nothing is configured it asks you for the details on first run.
5. Paired remote sites show up too: the tool lists availability zones, works out each remote
   PC's real address, skips the local AZ, and then queries the remote PC for its own clusters.
6. Fix to remote discovery: sites running a different Prism version (7.5 alongside 7.6) are no
   longer wrongly reported as unreachable, because the tool now tries any AZ that has an address
   rather than trusting a strict pairing-status match. The v4 API is the normal path throughout,
   with v3 and v2 used as fallbacks so an older or PE-only setup still works.

## Phase 3 — Drawing the topology (pre-2026-09-10)

7. Selecting a Prism Element draws that cluster on its own; selecting a Prism Central shows the
   clusters underneath it.
8. Two drawing styles, switched with `1`/`2`, `b`/`d`, `tab` or a click on the tab row:
   **basic** (CVM to host to switch) and **datacenter** (a rack per switch).
9. Each host is shown under the physical switch it is actually cabled to, discovered from the
   host NICs; hosts with no switch information are labelled `null` rather than hidden.
10. The panes gained readable chrome: italic pane titles, the basic/datacenter tabs on their own
    line, and a divider that is exactly as tall as the panes beside it.
11. The topology drawing can be zoomed and panned, so a large cluster no longer overflows the
    pane: `+`/`-` or the wheel to zoom, drag or shift+arrows to move, `0` to reset.
12. The right-hand pane is now called **Topology** (it used to say Visualise); the tab names are
    unchanged.

## Phase 4 — Third pane, details on click (pre-2026-09-10)

13. Press `L` for a pop-up legend of every key and mouse action in the bottom right; lowercase
    `l` still expands the inventory.
14. Hovering the topology highlights what is under the pointer, and clicking a node opens a
    third **Config** pane with its key/value details; clicking empty canvas closes it again.
15. For a Prism Central, Config lists the products that are actually enabled on it (Flow, AIOps,
    NCM, Self Service, DR, Marketplace). NDB is not reported by that API, so it never appears.
16. Fix to the Config pane: it keeps its bottom border and its lines no longer spill past the
    pane edge — long keys are shortened instead.
17. The Config pane has its own drag bar, so you can widen it against Topology without the
    Inventory pane shifting.

## Phase 5 — Mouse behaviour and the PC/AZ pairing graph (pre-2026-09-10)

18. On the basic tab, selecting a Prism Central draws a graph of the reachable PCs and AZs and
    how they are paired, rather than listing the clusters below it. The datacenter tab is
    unchanged.
19. Fix to hover: hover now works in terminals that support any-motion mouse reporting, and
    clicking still opens Config in those that do not.
20. Graph connectors are easier to follow: lines meet the sides of the boxes that face each
    other, never cross through a box, and branch with proper T-junctions instead of stubs.
21. The graph separates paired from unpaired PCs into labelled bands, and the layout no longer
    changes when you move the selection — so an unpaired PC can never appear to sit on a line
    between two paired ones.

## Phase 6 — Logging in to a site during the session (pre-2026-09-10)

22. A PC or PE that needs a password is still selectable, and a login overlay lets you supply
    one for the current session only; nothing is written back to `config.yaml`.
23. Fix to the above: every inventory row is selectable again. The first version required an
    address, which hid v4-discovered PEs because they carry none.
24. The login overlay only opens when you ask for it (a click, `enter`, or an authentication
    failure), is tied to the exact item you chose, prefills the address from AZ names such as
    `PC_10.136.107.235`, and ignores stray clicks while it is open — it used to flash open and
    shut and could not be typed into.
25. An availability zone with no address is shown as healthy unless the API explicitly says the
    link is down; typing an address for it makes it queryable.
26. Fix to the overlay's appearance: labels sit beside their input boxes at a fixed panel width,
    replacing a layout that stair-stepped the boxes down the screen. This came out of the audit
    in phase 7 below, and was the one bug from it fixed immediately; it is listed here to keep
    the overlay's story in one place.

## Phase 7 — Test and audit harness (2026-09-08)

27. The project gained a repeatable way to check itself: opt-in tests against real clusters
    (enabled with `NTNX_TEST_PCS`) plus a headless driver that exercises the whole interface at
    five terminal sizes. It confirmed nine bugs, now listed in [TODO.md](TODO.md) and reported by
    the tests as `KNOWN BUG <id>`; the overlay layout above was the first of them to be fixed.

## Phase 8 — Security review and the fixes it triggered (2026-09-10)

28. A read-only security review, [SECURITY_REVIEW.md](SECURITY_REVIEW.md), listing ten findings
    worst-first with fixes, plus the attack classes that do not apply. No behaviour changed.
29. Fix for the worst finding: the tool no longer sends your credentials to an address it learned
    from a remote system. Such a site appears as an amber `login required` node carrying that
    address, and is contacted only after you log in to it yourself.
30. Partial fix for the second finding: `--verify-tls` (or `NTNX_VERIFY_TLS`) turns on
    certificate verification, and while it is off you get a startup warning and a red
    `TLS: unverified` marker in the footer. Verification stays off by default on purpose, because
    Prism uses self-signed certificates; a custom-CA option is queued in [TODO.md](TODO.md).

## Phase 9 — Documentation and the Windows setup fix (2026-09-10)

31. [ARCHITECTURE.md](../ARCHITECTURE.md) rewritten as v2 to describe the three-pane design as it
    now is, with the previous version kept at [ARCHITECTURE_v1.md](ARCHITECTURE_v1.md).
32. [MANUAL.md](../MANUAL.md) added: an end-user guide covering install and cross-compile, first
    run, reading the three panes, keyboard and mouse, logging in to a paired AZ, security notes
    and troubleshooting on Linux, macOS and Windows. [README.md](../README.md) was corrected in
    the same pass, including a discovery description that the finding-1 fix had made untrue.
33. Fix to first-run setup on Windows: the wizard's input box draws correctly in PowerShell on
    Windows Server 2022, where its border used to break apart. Not yet confirmed on Windows by
    the reporter.

## Phase 10 — Settings overlay and the local cache (2026-10-01)

34. Press `S` for a **Settings** overlay, and you can ask the tool to keep a local copy of what
    it fetched and to stop hammering Prism. Tick *use cached data*, choose how many seconds to
    wait between refreshes (anything from 60 seconds up to just under 24 hours), press `enter`,
    and the choice is remembered for next time. `esc` closes without changing anything.
35. With the cache on, the status line tells you where the data came from: **`cached info`** in
    purple, with the time it was last written, means the clusters have not changed and nothing
    was asked of the API; **`updating the cache`** in blue means something did change, so you are
    already looking at the fresh data while the copy on disk catches up. Each day gets its own
    file under a `cache` folder next to the program, and files older than 30 days are tidied away.
36. Leaving the cache off — which is the default — changes nothing at all: the same five-second
    polling, the same status line, and no `cache` folder is created.

## Phase 11 — Reports from Prism Central (2026-10-31)

37. Press `R` on a Prism Central or availability zone and you get a **Reports** overlay listing
    the report definitions that Prism already has, with its own built-in ones marked. Pick one,
    choose PDF or CSV with `f`, choose how much history to cover with `←`/`→` (last 24 hours,
    7 days or 30 days), and press `enter` to have Prism build it.
38. The report is fetched and saved for you, into a `reports` folder next to the program, named
    after the report and the time. The status line follows along: blue while Prism is working,
    including whatever progress Prism itself reports, then green with the saved file's path, or
    red with the reason if it did not work. The dashboard stays usable the whole time.
39. `tab` switches to the reports already generated on that Prism Central, where `enter`
    downloads one again and `x` deletes one you no longer want.
40. Reports are offered on Prism Central and AZ rows only. Pressing `R` on a cluster says so
    rather than failing later, because report definitions only exist on Prism Central. An AZ has
    to be logged into first, the same as viewing its configuration.
41. Note that generating a report is the one and only thing this tool asks Prism to *create* —
    everything else it does is read-only — so it needs an account with report permissions. The
    overlay says so next to the generate action.

---

## In progress

Nothing in progress.
