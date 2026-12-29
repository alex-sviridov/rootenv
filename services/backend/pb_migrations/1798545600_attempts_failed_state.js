/// <reference path="../pb_data/types.d.ts" />
migrate((app) => {
  const collection = app.findCollectionByNameOrId("attempts")
  collection.fields.getByName("current_state").values = [
    "new", "provisioning", "provisioned", "failed", "decommissioning", "decommissioned",
  ]
  return app.save(collection)
}, (app) => {
  const collection = app.findCollectionByNameOrId("attempts")
  collection.fields.getByName("current_state").values = [
    "new", "provisioning", "provisioned", "decommissioning", "decommissioned",
  ]
  return app.save(collection)
})
