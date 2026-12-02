import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'
import Support from '../src/views/Support.vue'

afterEach(() => {
  vi.unstubAllGlobals()
  document.body.replaceChildren()
})

it('pairs a customer request by pasted digits and sends a developer offer without a code', async () => {
  const uuid = '6f619184-82c7-4d20-a3a0-b262d44fa8a7'
  const pending = {
    id: 'customer-request', device_id: uuid, initiator: 'customer', state: 'pending',
    duration_minutes: 30, expires_at: new Date(Date.now() + 60_000).toISOString(),
  }
  const publicKey = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA'
  const api = '/api/v1/sessions'
  const fetch = vi.fn(async (url: string, init?: RequestInit) => {
    if (url === api + '/login') return new Response(null, { status: 204 })
    if (url === api + '/preferences') return Response.json({ locale: 'en' })
    if (url === api) return Response.json([pending])
    if (url === api + '/devices') return Response.json([uuid])
    if (url === api + '/device-aliases') return Response.json({ [uuid]: 'Workshop' })
    if (url === api + '/device-uuids') return Response.json({ [uuid]: uuid })
    if (url === api + '/customer-request/request-ssh') {
      if (JSON.parse(String(init?.body)).pairing_code === '123456') {
        return Response.json({ error: 'pairing_code_mismatch' }, { status: 403 })
      }
      return Response.json({ ...pending, state: 'approved' })
    }
    if (url === api + '/offer-ssh') {
      return Response.json({ ...pending, id: 'offer', initiator: 'developer', state: 'requested' })
    }
    throw new Error('Unexpected request ' + url)
  })
  vi.stubGlobal('fetch', fetch)
  const sidebar = document.createElement('aside')
  sidebar.id = 'knock-support-sidebar'
  document.body.append(sidebar)
  const wrapper = mount(Support, { attachTo: document.body })
  try {
    await flushPromises()
    expect(wrapper.get('.request-item').text()).toContain(uuid)
    expect(wrapper.get('.request-item').text()).toContain('Workshop')
    const input = wrapper.get<HTMLInputElement>('#knock-pairing-code')
    const form = wrapper.get('form.offer-panel')
    const submit = form.get<HTMLButtonElement>('button:not([type])')
    expect(input.attributes('inputmode')).toBe('numeric')
    expect(submit.element.disabled).toBe(true)
    await form.get('textarea').setValue(publicKey)
    await input.setValue('123456')
    await form.trigger('submit')
    await flushPromises()
    expect(wrapper.get('#knock-pairing-error').text()).toContain('does not match')

    const paste = new Event('paste', { bubbles: true, cancelable: true })
    Object.defineProperty(paste, 'clipboardData', { value: { getData: () => '012 345' } })
    input.element.dispatchEvent(paste)
    await flushPromises()
    expect(input.element.value).toBe('012345')
    expect(submit.element.disabled).toBe(false)
    await form.trigger('submit')
    await flushPromises()
    expect(fetch.mock.calls).toContainEqual([
      api + '/customer-request/request-ssh',
      expect.objectContaining({ body: JSON.stringify({ public_key: publicKey, pairing_code: '012345' }) }),
    ])

    sidebar.querySelector<HTMLButtonElement>('.device-select')?.click()
    await flushPromises()
    const offer = document.querySelector<HTMLFormElement>('.offer-overlay form')!
    expect(offer.querySelector('.offer-device')?.textContent).toContain(uuid)
    expect(offer.querySelector('.offer-device')?.textContent).toContain('Workshop')
    expect(offer.querySelector('#knock-pairing-code')).toBeNull()
    const key = offer.querySelector('textarea')!
    key.value = publicKey
    key.dispatchEvent(new Event('input', { bubbles: true }))
    offer.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await flushPromises()
    expect(fetch.mock.calls).toContainEqual([
      api + '/offer-ssh',
      expect.objectContaining({ body: JSON.stringify({ device_id: uuid, public_key: publicKey, duration_minutes: 30 }) }),
    ])
  } finally {
    wrapper.unmount()
  }
})
