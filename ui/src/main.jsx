import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'

import App from './App.jsx'

// Tek global stil: eski panelin style.css'i bayt bayt ayni sekilde tasindi.
// Vite bunu panel.css olarak uretip index.html'e enjekte ediyor.
import './style.css'

createRoot(document.getElementById('kok')).render(
  <StrictMode>
    <App />
  </StrictMode>,
)
