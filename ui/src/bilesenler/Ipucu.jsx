import { useRef } from 'react'

import { useIpucu } from '../useIpucu.js'

// Ipucu, [data-ne] nitelikli elemanlarin acikllama kutusu. Icerigini ve
// konumunu React DEGIL, useIpucu hook'u imperatif olarak yaziyor --
// sebebi useIpucu.js'in basindaki notta.
export default function Ipucu() {
  const kutuRef = useRef(null)
  useIpucu(kutuRef)
  return <div id="ipucu" className="ipucu" hidden ref={kutuRef}></div>
}
