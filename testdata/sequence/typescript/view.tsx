function Panel(props: { title: string }) {
  return <div>{props.title}</div>;
}

function label(text: string): string {
  return text;
}

export function View() {
  return (
    <Panel title={label('title')}>
      <b>{label('child')}</b>
    </Panel>
  );
}
