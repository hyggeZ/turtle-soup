<script setup>
defineProps({ name: { type:String, required:true }, size: { type:Number, default:18 } })
</script>

<script>
const paths = {
  left: 'M20 12H4m7-7-7 7 7 7', right:'M4 12h16m-7-7 7 7-7 7',
  down:'m6 9 6 6 6-6', next:'m9 6 6 6-6 6', up:'M12 20V4m-7 7 7-7 7 7',
  external:'M5 19 19 5M6 5h13v13', close:'M5 5l14 14M19 5 5 19',
  check:'m4 12 5 5L20 6', copy:'M9 9h12v12H9zM5 15H3V3h12v2',
  done:'M21 12a9 9 0 1 1-4-7.5M8 12l3 3 10-10',
  eye:'M2 12s3.4-7 10-7 10 7 10 7-3.4 7-10 7S2 12 2 12Zm13 0a3 3 0 1 1-6 0 3 3 0 0 1 6 0',
  lock:'M5 10h14v11H5zM8 10V7a4 4 0 0 1 8 0v3m-4 4v3',
  pen:'m4 16 13-13 4 4-13 13-5 1zM14 6l4 4',
  idea:'M9 21h6M9 17c0-4-4-4-4-9a7 7 0 0 1 14 0c0 5-4 5-4 9ZM12 17v-6m-2-2 2 2 2-2',
  magic:'M10 4Q10 13 2 13Q10 13 10 22Q10 13 18 13Q10 13 10 4ZM19 2v6m-3-3h6',
  lamp:'M12 3v18M5 21h14M3 5h18l-4 5H7z',
  search:'M17 10A7 7 0 1 1 3 10a7 7 0 1 1 14 0ZM15 15l6 6',
  pause:'M8 6v12M16 6v12', play:'M6 4v16l13-8z',
  note:'M5 3h14v18H5zM9 8h6M9 12h6M9 16h3',
  book:'M3 5q5-2 9 1 4-3 9-1v15q-5-2-9 1-4-3-9-1zM12 6v15',
  warn:'M12 3 2 21h20L12 3ZM12 10v4m0 3v.3',
  clock:'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0ZM12 7v5l4 2',
  history:'M3 4v6h6M3 10a9 9 0 1 1 1 7M12 7v5l3 2',
  retry:'M3 4v6h6m6 4h6v6M3 10a9 9 0 0 1 16.5-3M21 14a9 9 0 0 1-16 4',
  tool:'M14 3a6 6 0 0 0-6 8L2 17l5 5 6-6a6 6 0 0 0 8-7l-4 4-5-5 5-5z',
  model:'m12 2 9 5v10l-9 5-9-5V7zM3 7l9 5 9-5m-9 5v10',
  shield:'M12 2 3 6v5q0 7 9 11 9-4 9-11V6zM8 12l3 3 5-6',
  layers:'m12 3 10 5-10 5L2 8zM2 12l10 5 10-5M2 16l10 5 10-5',
  bars:'M4 5h9M9 12h9m-5 7h8', user:'M16 7a4 4 0 1 1-8 0 4 4 0 1 1 8 0ZM4 21a8 7 0 1 1 16 0',
  bubble:'M21 11a9 8 0 1 1-17 4L2 21l6-2a9 8 0 0 1 13-8ZM8 10h8m-8 4h4',
  flag:'M5 22V4c6-3 8 3 15 0v11c-7 3-9-3-15 0',
  plus:'M12 5v14M5 12h14', minus:'M5 12h14'
}
</script>

<template>
  <svg aria-hidden="true" :width="size" :height="size" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
    <path :d="paths[name]" />
  </svg>
</template>
