import { STACK } from "../../lib/profile";

export default function Stack() {
  return (
    <section className="wrap sec" id="stack">
      <div className="sec-head">
        <h2>The stack</h2>
      </div>
      <dl className="stack">
        {STACK.map((g) => (
          <div className="grp" key={g.title}>
            <dt>{g.title}</dt>
            <dd className="tags">
              {g.tags.map((t) => (
                <span className="tag" key={t}>
                  {t}
                </span>
              ))}
            </dd>
          </div>
        ))}
      </dl>
    </section>
  );
}
