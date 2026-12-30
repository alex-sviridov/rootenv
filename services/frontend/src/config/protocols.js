// How a relay protocol looks on its button and on the tabs it opens.
export const protocolConfig = {
  exec: {
    label: 'exec',
    title: 'Shell in the container, every click opens another one',
    cls: 'bg-yellow-500/15 text-yellow-400',
    hoverCls: 'hover:bg-yellow-500/25',
  },
  console: {
    label: 'tty',
    title: 'Serial console of the virtual machine, one window per machine',
    cls: 'bg-red-500/15 text-red-400',
    hoverCls: 'hover:bg-red-500/25',
  },
}
