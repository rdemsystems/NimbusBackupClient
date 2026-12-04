import React, { useEffect, useState } from 'react'
import ReactDOM from 'react-dom/client'
import App from './App'
import './index.css'
import './theme-dark.css'
import { I18nProvider } from './i18n/i18nContext'
import { FluentProvider, webLightTheme, webDarkTheme } from '@fluentui/react-components'
import { applyCachedSize } from './components/SizeToggle'
import { applyCachedDark } from './components/ThemePicker'

// The size and the Dark theme the last start used, before the first frame,
// so the window does not open light and normal and then change.
applyCachedSize()
applyCachedDark()

// FluentProvider is required for any @fluentui/react-components component
// (DirectoryTree's folder tree) to render styled at all: it supplies the
// Griffel theme context those components read from. It follows the Dark
// theme (the theme-dark class on <html>, set by ThemePicker.jsx).
function Root() {
  const isDark = () => document.documentElement.classList.contains('theme-dark')
  const [dark, setDark] = useState(isDark)
  useEffect(() => {
    const watch = new MutationObserver(() => setDark(isDark()))
    watch.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] })
    return () => watch.disconnect()
  }, [])
  return (
    <FluentProvider theme={dark ? webDarkTheme : webLightTheme}>
      <I18nProvider>
        <App />
      </I18nProvider>
    </FluentProvider>
  )
}

ReactDOM.createRoot(document.getElementById('root')).render(
  <React.StrictMode>
    <Root />
  </React.StrictMode>,
)
