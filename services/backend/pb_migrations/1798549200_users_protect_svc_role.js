/// <reference path="../pb_data/types.d.ts" />
// svc_role gives access to all attempts, so only a superuser may set it.
migrate((app) => {
  const collection = app.findCollectionByNameOrId("users")
  collection.createRule = "@request.body.svc_role:isset = false"
  collection.updateRule = "id = @request.auth.id && @request.body.svc_role:isset = false"
  return app.save(collection)
}, (app) => {
  const collection = app.findCollectionByNameOrId("users")
  collection.createRule = ""
  collection.updateRule = "id = @request.auth.id"
  return app.save(collection)
})
