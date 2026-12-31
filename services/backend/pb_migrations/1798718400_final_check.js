/// <reference path="../pb_data/types.d.ts" />
// The final check of a lab, see docs/adr/0007. labs.final_page is public through labs_userview,
// labs.final_check is not: it holds the scripts.

migrate((app) => {
  const labs = app.findCollectionByNameOrId("labs")
  labs.fields.add(new JSONField({ name: "final_page" }), new JSONField({ name: "final_check" }))
  app.save(labs)

  const attempts = app.findCollectionByNameOrId("attempts")
  attempts.fields.add(new JSONField({ name: "final_check" }))
  attempts.fields.getByName("desired_state").values = ["provisioned", "finished", "decommissioned"]
  app.save(attempts)

  const view = app.findCollectionByNameOrId("labs_userview")
  view.viewQuery = view.viewQuery.replace("l.content,", "l.content, l.final_page,")
  app.save(view)
}, (app) => {
  const view = app.findCollectionByNameOrId("labs_userview")
  view.viewQuery = view.viewQuery.replace("l.content, l.final_page,", "l.content,")
  app.save(view)

  const attempts = app.findCollectionByNameOrId("attempts")
  attempts.fields.removeByName("final_check")
  attempts.fields.getByName("desired_state").values = ["provisioned", "decommissioned"]
  app.save(attempts)

  const labs = app.findCollectionByNameOrId("labs")
  labs.fields.removeByName("final_page")
  labs.fields.removeByName("final_check")
  app.save(labs)
})
