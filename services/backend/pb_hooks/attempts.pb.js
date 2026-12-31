// ─── Before update: users may only finish or end an attempt ─────────────────
onRecordUpdateRequest((e) => {
    // Superusers and attempt-controller may write any field.
    const isService = e.auth && e.auth.getString("svc_role") === "attempt-controller"
    if (e.hasSuperuserAuth() || isService) { e.next(); return }

    for (const field of Object.keys(e.requestInfo().body)) {
        if (field !== "desired_state") {
            throw new ForbiddenError(field + " is read-only")
        }
    }
    const before = e.record.original()
    switch (e.record.getString("desired_state")) {
    case "decommissioned":
        break
    case "finished":
        if (before.getString("desired_state") !== "provisioned" || before.getString("current_state") !== "provisioned") {
            throw new ForbiddenError("only a running attempt can be finished")
        }
        if ((JSON.parse(before.getString("final_check") || "null") || {}).state !== "open") {
            throw new ForbiddenError("the lab has no final check")
        }
        break
    default:
        // Starting an old attempt again would bypass the limit of one active attempt.
        throw new ForbiddenError("an attempt can only be finished or decommissioned")
    }
    e.next()
}, "attempts")

// ─── Before create: validate, set initial states ─────────────────────────────
onRecordCreateRequest((e) => {
    const auth = e.auth
    if (!auth) throw new UnauthorizedError("authentication required")

    // Users may send any field, also a passed final check.
    e.record.set("final_check", null)

    const labId = e.record.getString("lab")
    if (labId) {
        try {
            const labRecords = $app.findRecordsByFilter(
                "labs",
                "id = {:id}",
                "",
                1,
                0,
                { id: labId }
            )
            if (labRecords.length > 0) {
                e.record.set("lab_name", labRecords[0].getString("title"))
                if (JSON.parse(labRecords[0].getString("final_page") || "null")) {
                    e.record.set("final_check", { state: "open" })
                }
            }
        } catch (_) {}
    }

    let active = []
    try {
        active = $app.findRecordsByFilter(
            "attempts",
            "user = {:userId} && current_state != 'decommissioned'",
            "", 1, 0,
            { userId: auth.id }
        )
    } catch (_) {}
    if (active.length > 0) {
        throw new BadRequestError("active attempt already exists: " + active[0].getString("lab_name"))
    }

    e.record.set("current_state", "new")
    e.record.set("desired_state", "provisioned")

    console.log(`[attempt:new] user=${auth.id} lab=${labId} → starting`)
    e.next()
}, "attempts")