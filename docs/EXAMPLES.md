# Example WhatsApp conversations

These show the intended behaviour, including what the assistant must *not* do.
Tool calls are the MCP calls Assistant makes behind the scenes; the parent never sees
them.

---

## 1. Father, private chat — a breastfeed with an uncertainty

```
Afdal:  baru selesai nyusuin, kiri 12 menit, nelennya kedengeran
```
`record_feeding { mode: "breastfeeding", breast_side: "left", duration_min: 12,
swallow_observed: true, transfer_status: "effective" }`

```
Assistant: Tercatat: menyusui kiri 12 menit, transfer efektif (terlihat/didengar menelan),
jam 09.42. Total hari ini 4 kali menyusui, 2 di antaranya tercatat efektif.
```

```
Afdal:  tadi nyusuin tapi kayaknya cuma nempel doang, ga tau keluar atau nggak
```
`record_feeding { mode: "breastfeeding", transfer_status: "uncertain",
latch_observed: false }` → duration omitted, amount omitted.

```
Assistant: Tercatat sebagai percobaan menyusui, transfer ASI belum pasti, jam 10.15.
Aku tidak bisa memperkirakan berapa ml yang masuk dari sesi menyusui — itu perlu
ditimbang atau dinilai langsung oleh bidan/dokter anak kalau Ibu khawatir.
```

---

## 2. Mother, family group — a diaper, plus a mixed feed

```
Rizka:  pup warna ijo kecoklatan, agak cair
```
`record_diaper { classification: "transitional" }`

```
Assistant: Tercatat: BAB transisi (hijau kecoklatan) jam 11.05 oleh Rizka.
Hari ini: 3 pipis, 2 BAB.
```

```
Rizka:  habis nyusui 10 menit terus tak kasih sufor 30 ml soalnya masih nangis
```
`record_feeding { mode: "breastfeeding_and_bottle", duration_min: 10, transfer_status: "unknown",
amounts: [{ kind: "formula", amount_ml: 30 }] }`

```
Assistant: Tercatat: menyusui 10 menit + sufor 30 ml, jam 11.40. Total sufor hari ini 30 ml.
```

---

## 3. Unknown amount vs zero — the distinction that matters

```
Afdal:  kasih ASIP tapi lupa berapa ml-nya
```
`record_feeding { mode: "bottle", amounts: [{ kind: "expressed_breast_milk", amount_ml: null }] }`

```
Assistant: Tercatat: ASIP, jumlah tidak dicatat. Kalau ingat nanti, bilang saja —
bisa aku koreksi.
```

```
Afdal:  coba suapi tapi dia nolak, 0 ml masuk
```
`record_feeding { mode: "bottle", amounts: [{ kind: "formula", amount_ml: 0 }] }`

```
Assistant: Tercatat: sufor 0 ml (ditolak).
```

The daily summary reports these differently: one unknown-amount record, one measured
0 ml. They are never merged.

---

## 4. Correcting a record

```
Rizka:  tadi aku salah input, sufornya 45 ml bukan 30
```
`query_events { from_date: "2026-11-22", to_date: "2026-11-22", kind: "feeding" }`
→ finds event id, then
`correct_event { event_id: "9f3c…", reason: "sufor 45 ml, bukan 30",
                 feeding: { mode: "breastfeeding_and_bottle", duration_min: 10,
                            amounts: [{ kind: "formula", amount_ml: 45 }] } }`

```
Assistant: Sudah dikoreksi jadi 45 ml. Versi 30 ml tetap tersimpan di riwayat
(revisi 2, oleh Rizka). Total sufor hari ini sekarang 45 ml.
```

Nothing is deleted, and the audit trail records who changed what and why.

---

## 5. A group member who is not a parent

```
Family group, Cousin:  baby-nya udah minum belum? catat dong 60 ml
```
The model attempts the call; the plugin signs the *cousin's* JID, the tracker does not
recognise it:

```json
{"ok": false, "error": {"code": "unauthorized_sender",
 "message": "this WhatsApp sender is not an authorized parent for this baby's records."}}
```

```
Assistant: Maaf, aku cuma bisa mencatat dari Afdal atau Rizka — pengirim pesan ini
belum terdaftar sebagai orang tua. Tidak ada data yang dicatat.
```

If the same sentence comes from a parent, the record is created and attributed to
them, not to whoever asked.

---

## 6. Asking for the day

```
Afdal:  ringkasan hari ini
```
`get_daily_summary { date: "2026-11-22" }`

```
Assistant: Ringkasan 22 Nov (WIB):
• Menyusui: 6 percobaan — 3 efektif, 2 belum pasti, 1 transfer tidak diketahui
• Total menit menyusui tercatat: 58 menit
• Sufor: 2 kali, total 75 ml. ASIP: 1 kali, jumlah tidak dicatat
• Popok: 5 basah, 2 BAB (1 mekonium, 1 transisi)
• Catatan data: 1 catatan ASIP tanpa jumlah, 2 sesi tanpa durasi

Ini hanya ringkasan catatan, bukan penilaian kecukupan ASI. Kalau Ibu/Ayah ingin
menilai asupan atau output, itu lebih tepat dibahas dengan bidan atau dokter anak.
```

---

## 7. When the LLM is unavailable

Recording does not depend on the model. A structured message can be replayed by the
gateway's retry path, and idempotency means the retried call returns the original
event instead of a second one. The tracker keeps serving `serve`-mode health and
backups regardless; only the conversational layer pauses.
