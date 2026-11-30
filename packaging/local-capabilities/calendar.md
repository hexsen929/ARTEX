# Calendar task windows

The `/function/schedules` page and `/api/schedules/*` routes manage one-shot
(including explicit date ranges) and weekly execution windows for existing live
tasks. Times use either Asia/Shanghai or the server's system timezone. Overnight
windows, 24:00 ends, open-ended execution and overlapping window unions are
supported. Nothing is scheduled by copying this module: new plans start disabled.

Versioned migration 0023 adds plans, bindings, bounded history and two task-owned
pause/override fields. Saving/deleting requires the current version; binding
validation is transactional and refuses archived/deleting tasks. Runtime window
transitions do not change the configuration version or edit timestamp. Saving
an enabled configuration clears earlier per-task manual releases so old open-ended
overrides cannot outlive the new calendar rules. Deleting
or disabling a plan releases future automatic control and does not itself run,
resume or stop tasks; tasks left paused remain paused until explicitly resumed.

The coordinator runs beside the existing native trigger scheduler and before its
regular FIFO promotion. It pauses tasks outside the union of enabled windows and
resumes only pauses it owns. A later manual pause clears calendar ownership;
terminal tasks are never revived. Explicitly arming currently paused tasks is a
separate user choice when saving a plan. Run now is an explicit manual resume of
selected tasks, subject to the original task/concurrency admission. It records
individual admission results, not successful exploitation or task completion.

The native admission path and FIFO promotion recheck calendar eligibility.
Consequently a task queued inside an open window cannot gain a slot after that
window ends. A manual task resume overrides the closed window until the earliest
next configured end; with no end it remains under explicit operator control.
Window-close removes expired queued tasks through the original pause operation.
Model readiness, queue order, task timeout budgets, goals and claim leases retain
the BaaRai implementation.

An unrecorded window already open when the application starts is marked missed
and is not replayed. Previously recorded windows can continue, while explicit
configuration edits are new decisions. Human pauses are not silently converted
into a schedule resume. Calendars coordinate one native application instance;
this module does not make BaaRai a distributed task-execution system.

Archived tasks cannot be newly bound. Their ID bindings may remain as metadata
while the native cold stub exists, but no archived task is executed. Restore
clears calendar-owned pause and manual-override flags; it does not grant an old
calendar permission to resume a restored task. Global plans/history are not
included in individual task archive packages.
