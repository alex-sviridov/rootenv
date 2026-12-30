import { describe, it, expect } from 'vitest'
import { labPath } from '../labs'

describe('labPath', () => {
  it('splits the id into folder and slug', () => {
    expect(labPath('deeplinux_deepssh')).toBe('/labs/deeplinux/deepssh')
  })

  it('keeps nested folders together', () => {
    expect(labPath('networking_advanced_bgp')).toBe('/labs/networking_advanced/bgp')
  })
})
