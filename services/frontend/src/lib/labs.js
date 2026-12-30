// Lab ids look like `<folder>_<slug>`. Folder ids may contain underscores, slugs may not.
export function labPath(labId) {
  const split = labId.lastIndexOf('_')
  return `/labs/${labId.slice(0, split)}/${labId.slice(split + 1)}`
}
