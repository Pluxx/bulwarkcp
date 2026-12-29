// Rings the terminal bell when Pi has finished, so that the panel can tell the person.
export default function (pi) {
  pi.on('agent_settled', () => {
    process.stdout.write('\x07');
  });
}
