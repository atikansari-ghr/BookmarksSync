import { useRef, useState } from 'react'
import { ApiError } from '../api'
import { ACCENTS, appearanceSetting, STYLES, type Appearance } from '../appearance'
import { Section } from '../components/common'
import { useApp } from '../context'
import { InfoTip } from '../help/InfoTip'

/**
 * The personal interface style: Clean, Glass or Hybrid, an accent, light or dark,
 * and the reduced transparency and motion switches. Each change shows at once and
 * is saved to the account, so it follows the person to every browser.
 */
export function AppearanceSection({ notify }: { notify: (message: string) => void }) {
  const { client, appearance, setAppearance } = useApp()
  const [error, setError] = useState('')
  const version = useRef(0)

  async function change<K extends keyof Appearance>(key: K, value: Appearance[K]) {
    const previous = appearance
    const mine = ++version.current
    setError('')
    setAppearance({ ...appearance, [key]: value })
    const [setting, raw] = appearanceSetting(key, value)
    try {
      await client.request('PATCH', '/api/v1/me/settings', { [setting]: raw })
      if (mine === version.current) notify('Appearance saved.')
    } catch (e) {
      if (mine !== version.current) return
      setAppearance(previous)
      setError(e instanceof ApiError ? e.message : 'Your appearance could not be saved.')
    }
  }

  return (
    <Section title="Appearance" intro="Choose how both workspaces look for you. Your choice is saved to your account.">
      {error && <p className="error" role="alert">{error}</p>}
      <fieldset className="style-picker">
        <legend>Style <InfoTip label="interface styles" article="user/getting-started">Hybrid keeps Administration compact and solid and My Bookmarks translucent. Clean is solid everywhere, Glass translucent everywhere.</InfoTip></legend>
        {STYLES.map((s) => (
          <label key={s.value} className={appearance.style === s.value ? 'style-option selected' : 'style-option'}>
            <input type="radio" name="ui-style" value={s.value} checked={appearance.style === s.value} onChange={() => void change('style', s.value)} />
            <span className={`style-preview preview-${s.value}`} aria-hidden="true"><span /><span /><span /></span>
            <span className="style-text"><strong>{s.label}</strong><span className="muted small">{s.help}</span></span>
          </label>
        ))}
      </fieldset>
      <div className="appearance-grid">
        <fieldset className="seg-field">
          <legend>Colors</legend>
          <div className="seg" role="presentation">
            {(['light', 'dark'] as const).map((v) => (
              <label key={v} className={appearance.scheme === v ? 'seg-option selected' : 'seg-option'}>
                <input type="radio" name="ui-scheme" value={v} checked={appearance.scheme === v} onChange={() => void change('scheme', v)} />
                {v === 'light' ? 'Light' : 'Dark'}
              </label>
            ))}
          </div>
        </fieldset>
        <label className="field">
          <span>Accent</span>
          <select value={appearance.accent} onChange={(e) => void change('accent', e.target.value as Appearance['accent'])}>
            {ACCENTS.map((a) => <option key={a.value} value={a.value}>{a.label}</option>)}
          </select>
        </label>
      </div>
      <label className="check">
        <input type="checkbox" checked={appearance.reducedTransparency} onChange={(e) => void change('reducedTransparency', e.target.checked)} />
        <span>Reduce transparency <span className="muted small">Uses solid panels instead of blurred glass, which can be easier to read.</span></span>
      </label>
      <label className="check">
        <input type="checkbox" checked={appearance.reducedMotion} onChange={(e) => void change('reducedMotion', e.target.checked)} />
        <span>Reduce motion <span className="muted small">Turns off animations and transitions. Your system setting is always respected too.</span></span>
      </label>
    </Section>
  )
}
