// Standalone zero-dependency QR Code generator for Sherme VPN
// Generates clean, crisp SVG QR codes offline for VLESS, VMess, TUIC, Hy2, WireGuard
(function (global) {
  'use strict';

  // Galois Field GF(256) math
  const EXP_TABLE = new Uint8Array(512);
  const LOG_TABLE = new Uint8Array(256);
  (function () {
    let x = 1;
    for (let i = 0; i < 255; i++) {
      EXP_TABLE[i] = x;
      EXP_TABLE[i + 255] = x;
      LOG_TABLE[x] = i;
      x = (x << 1) ^ (x & 128 ? 0x11d : 0);
    }
    LOG_TABLE[0] = 0;
  })();

  function gfMul(x, y) {
    if (x === 0 || y === 0) return 0;
    return EXP_TABLE[LOG_TABLE[x] + LOG_TABLE[y]];
  }

  // Reed-Solomon generator polynomial
  function rsGenPoly(n) {
    let poly = [1];
    for (let i = 0; i < n; i++) {
      const next = new Array(poly.length + 1).fill(0);
      const root = EXP_TABLE[i];
      for (let j = 0; j < poly.length; j++) {
        next[j] ^= gfMul(poly[j], root);
        next[j + 1] ^= poly[j];
      }
      poly = next;
    }
    return poly;
  }

  function rsEncode(data, ecCount) {
    const gen = rsGenPoly(ecCount);
    const res = new Uint8Array(data.length + ecCount);
    res.set(data);
    for (let i = 0; i < data.length; i++) {
      const coef = res[i];
      if (coef !== 0) {
        for (let j = 0; j < gen.length; j++) {
          res[i + j] ^= gfMul(gen[j], coef);
        }
      }
    }
    return res.slice(data.length);
  }

  // QR specifications: capacities (Level L), EC codewords per block, blocks count
  // Support versions 1 to 14 (capacity up to 652 bytes, ample for all VPN URIs)
  const VERSIONS = [
    null,
    { size: 21, totalWords: 26, ecPerBlock: 7, blocks: 1, align: [] },
    { size: 25, totalWords: 44, ecPerBlock: 10, blocks: 1, align: [6, 18] },
    { size: 29, totalWords: 70, ecPerBlock: 15, blocks: 1, align: [6, 22] },
    { size: 33, totalWords: 100, ecPerBlock: 20, blocks: 1, align: [6, 26] },
    { size: 37, totalWords: 134, ecPerBlock: 26, blocks: 1, align: [6, 30] },
    { size: 41, totalWords: 172, ecPerBlock: 18, blocks: 2, align: [6, 34] },
    { size: 45, totalWords: 196, ecPerBlock: 20, blocks: 2, align: [6, 22, 38] },
    { size: 49, totalWords: 242, ecPerBlock: 24, blocks: 2, align: [6, 24, 42] },
    { size: 53, totalWords: 292, ecPerBlock: 30, blocks: 2, align: [6, 26, 46] },
    { size: 57, totalWords: 346, ecPerBlock: 18, blocks: 4, align: [6, 28, 50] },
    { size: 61, totalWords: 404, ecPerBlock: 20, blocks: 4, align: [6, 30, 54] },
    { size: 65, totalWords: 466, ecPerBlock: 24, blocks: 4, align: [6, 32, 58] },
    { size: 69, totalWords: 532, ecPerBlock: 26, blocks: 4, align: [6, 34, 62] },
    { size: 73, totalWords: 581, ecPerBlock: 30, blocks: 4, align: [6, 26, 46, 66] }
  ];

  function getBestVersion(dataByteLen) {
    for (let v = 1; v < VERSIONS.length; v++) {
      const info = VERSIONS[v];
      const dataWords = info.totalWords - info.ecPerBlock * info.blocks;
      const countBits = v <= 9 ? 8 : 16;
      const maxDataBytes = Math.floor((dataWords * 8 - 4 - countBits) / 8);
      if (dataByteLen <= maxDataBytes) return v;
    }
    return VERSIONS.length - 1;
  }

  function encodeData(utf8Bytes, version) {
    const info = VERSIONS[version];
    const dataWords = info.totalWords - info.ecPerBlock * info.blocks;
    const bits = [];
    function pushBits(val, len) {
      for (let i = len - 1; i >= 0; i--) bits.push((val >>> i) & 1);
    }

    // Mode Byte: 0100
    pushBits(4, 4);
    // Character count indicator
    pushBits(utf8Bytes.length, version <= 9 ? 8 : 16);
    // Data bytes
    for (let b of utf8Bytes) pushBits(b, 8);
    // Terminator (up to 4 zeroes)
    const totalDataBits = dataWords * 8;
    const termLen = Math.min(4, totalDataBits - bits.length);
    pushBits(0, termLen);
    // Bit padding to 8-bit boundary
    while (bits.length % 8 !== 0) bits.push(0);
    // Byte padding (0xEC, 0x11 alternate)
    const bytes = [];
    for (let i = 0; i < bits.length; i += 8) {
      let b = 0;
      for (let j = 0; j < 8; j++) b = (b << 1) | bits[i + j];
      bytes.push(b);
    }
    const padBytes = [0xec, 0x11];
    let padIdx = 0;
    while (bytes.length < dataWords) {
      bytes.push(padBytes[padIdx % 2]);
      padIdx++;
    }

    // Split into blocks and add Reed-Solomon EC
    const k = Math.floor(dataWords / info.blocks);
    const extra = dataWords % info.blocks;
    const blocksData = [];
    const blocksEc = [];
    let offset = 0;
    for (let b = 0; b < info.blocks; b++) {
      const bLen = k + (b >= info.blocks - extra ? 1 : 0);
      const bData = new Uint8Array(bytes.slice(offset, offset + bLen));
      offset += bLen;
      blocksData.push(bData);
      blocksEc.push(rsEncode(bData, info.ecPerBlock));
    }

    // Interleave data codewords
    const interleaved = [];
    const maxDataLen = Math.max(...blocksData.map(b => b.length));
    for (let i = 0; i < maxDataLen; i++) {
      for (let b = 0; b < info.blocks; b++) {
        if (i < blocksData[b].length) interleaved.push(blocksData[b][i]);
      }
    }
    // Interleave error correction codewords
    for (let i = 0; i < info.ecPerBlock; i++) {
      for (let b = 0; b < info.blocks; b++) {
        interleaved.push(blocksEc[b][i]);
      }
    }
    return interleaved;
  }

  // Format info (Level L, Mask 0..7)
  const FORMAT_INFOS = [
    0x77c4, 0x72f3, 0x7daa, 0x789d, 0x662f, 0x6318, 0x6c41, 0x6976
  ];

  function createMatrix(version, dataCodewords) {
    const info = VERSIONS[version];
    const size = info.size;
    const matrix = Array.from({ length: size }, () => new Array(size).fill(null));
    const reserved = Array.from({ length: size }, () => new Array(size).fill(false));

    function setMod(r, c, val, isRes = true) {
      if (r >= 0 && r < size && c >= 0 && c < size) {
        matrix[r][c] = val ? 1 : 0;
        if (isRes) reserved[r][c] = true;
      }
    }

    // 1. Finder patterns (7x7) + Separators (8x8)
    function drawFinder(topR, leftC) {
      for (let r = -1; r <= 7; r++) {
        for (let c = -1; c <= 7; c++) {
          const row = topR + r;
          const col = leftC + c;
          if (row < 0 || row >= size || col < 0 || col >= size) continue;
          if (r >= 0 && r <= 6 && c >= 0 && c <= 6) {
            const isBlack = (r === 0 || r === 6 || c === 0 || c === 6 || (r >= 2 && r <= 4 && c >= 2 && c <= 4));
            setMod(row, col, isBlack);
          } else {
            setMod(row, col, false);
          }
        }
      }
    }
    drawFinder(0, 0);
    drawFinder(0, size - 7);
    drawFinder(size - 7, 0);

    // 2. Alignment patterns (5x5) for Version >= 2
    const alignCoords = info.align;
    for (let r of alignCoords) {
      for (let c of alignCoords) {
        // Skip finder areas
        if ((r <= 8 && c <= 8) || (r <= 8 && c >= size - 8) || (r >= size - 8 && c <= 8)) continue;
        for (let dr = -2; dr <= 2; dr++) {
          for (let dc = -2; dc <= 2; dc++) {
            const isB = Math.max(Math.abs(dr), Math.abs(dc)) !== 1;
            setMod(r + dr, c + dc, isB);
          }
        }
      }
    }

    // 3. Timing patterns
    for (let i = 8; i < size - 8; i++) {
      if (!reserved[6][i]) setMod(6, i, i % 2 === 0);
      if (!reserved[i][6]) setMod(i, 6, i % 2 === 0);
    }
    // Dark module
    setMod(size - 8, 8, true);

    // 4. Reserve format info areas
    for (let i = 0; i < 9; i++) {
      if (i !== 6) { reserved[8][i] = true; reserved[i][8] = true; }
    }
    for (let i = size - 8; i < size; i++) {
      reserved[8][i] = true; reserved[i][8] = true;
    }

    // 5. Place data bits (Mask 0: (r + c) % 2 === 0 is standard and efficient)
    const maskIdx = 0;
    const bits = [];
    for (let byte of dataCodewords) {
      for (let i = 7; i >= 0; i--) bits.push((byte >>> i) & 1);
    }

    let bitIdx = 0;
    let upward = true;
    for (let rightCol = size - 1; rightCol > 0; rightCol -= 2) {
      if (rightCol === 6) rightCol--; // Skip vertical timing pattern
      const rows = upward ? Array.from({ length: size }, (_, i) => size - 1 - i) : Array.from({ length: size }, (_, i) => i);
      for (let r of rows) {
        for (let c of [rightCol, rightCol - 1]) {
          if (!reserved[r][c]) {
            let bit = bitIdx < bits.length ? bits[bitIdx++] : 0;
            // Apply mask 0: flip if (r + c) % 2 == 0
            if ((r + c) % 2 === 0) bit ^= 1;
            matrix[r][c] = bit;
          }
        }
      }
      upward = !upward;
    }

    // 6. Draw format info (Format string for Level L + Mask 0)
    const fmt = FORMAT_INFOS[maskIdx];
    for (let i = 0; i < 15; i++) {
      const bit = (fmt >>> (14 - i)) & 1;
      // Top-left
      if (i < 6) matrix[8][i] = bit;
      else if (i < 8) matrix[8][i + 1] = bit;
      else if (i === 8) matrix[7][8] = bit;
      else matrix[14 - i][8] = bit;

      // Bottom-left and Top-right
      if (i < 7) matrix[size - 1 - i][8] = bit;
      else matrix[8][size - 15 + i] = bit;
    }

    return matrix;
  }

  function generateQRCodeSVG(text, size = 260) {
    if (!text) return '';
    const encoder = new TextEncoder();
    const utf8Bytes = encoder.encode(text);
    const version = getBestVersion(utf8Bytes.length);
    const dataCodewords = encodeData(utf8Bytes, version);
    const matrix = createMatrix(version, dataCodewords);
    const modCount = matrix.length;
    const margin = 3;
    const totalDim = modCount + margin * 2;

    let pathD = '';
    for (let r = 0; r < modCount; r++) {
      for (let c = 0; c < modCount; c++) {
        if (matrix[r][c] === 1) {
          const x = c + margin;
          const y = r + margin;
          pathD += `M${x},${y}h1v1h-1z `;
        }
      }
    }

    return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${totalDim} ${totalDim}" width="${size}" height="${size}" shape-rendering="crispEdges" style="background:#090a0f; border-radius:8px; border:1px solid #27272a; padding:6px; box-shadow:0 8px 24px rgba(0,0,0,0.6);">
      <rect width="100%" height="100%" fill="#090a0f" />
      <path d="${pathD}" fill="#38bdf8" />
    </svg>`;
  }

  const root = typeof window !== 'undefined' ? window : (typeof global !== 'undefined' ? global : this);
  root.ShermeQR = {
    generateSVG: generateQRCodeSVG
  };
  if (typeof module !== 'undefined' && module.exports) {
    module.exports = root.ShermeQR;
  }
})(typeof window !== 'undefined' ? window : (typeof global !== 'undefined' ? global : this));
