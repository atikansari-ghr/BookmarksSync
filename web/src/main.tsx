import { createRoot } from 'react-dom/client'
import { App } from './App'
import './styles.css'
import './refine.css'
import './help/help.css'

createRoot(document.getElementById('root') as HTMLElement).render(<App />)
