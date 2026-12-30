// ─── Before update: users may only end an attempt ───────────────────────────
onRecordUpdateRequest((e) => {
    // Superusers and attempt-controller may write any field.
    const isService = e.auth && e.auth.getString("svc_role") === "attempt-controller"
    if (e.hasSuperuserAuth() || isService) { e.next(); return }

    for (const field of Object.keys(e.requestInfo().body)) {
        if (field !== "desired_state") {
            throw new ForbiddenError(field + " is read-only")
        }
    }
    // Starting an old attempt again would bypass the limit of one active attempt.
    if (e.record.getString("desired_state") !== "decommissioned") {
        throw new ForbiddenError("an attempt can only be decommissioned")
    }
    e.next()
}, "attempts")

// ─── Before create: validate, set initial states, create attempt_configs ──────
onRecordCreateRequest((e) => {
    const auth = e.auth
    if (!auth) throw new UnauthorizedError("authentication required")

    const labId = e.record.getString("lab")
    let labEnvironment = null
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
                labEnvironment = labRecords[0].get("environment")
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