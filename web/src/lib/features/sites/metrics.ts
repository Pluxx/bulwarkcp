import { chartsByGroup, type ChartSpec, type Metric } from '#lib/features/monitoring/series.ts';

const capitalize = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);

/** Metrics of one site, recorded or not. Their ids start with "site.<name>.". */
export const metricsOf = (site: string, catalog: readonly Metric[]) => catalog.filter(({ id }) => id.startsWith(`site.${site}.`));

/** Charts for the page of a site, where repeating the name of the site in every title only takes space. */
export function chartsOf(site: string, catalog: readonly Metric[]): ChartSpec[] {
  const short = (title: string) => (title.startsWith(`${site}: `) ? title.slice(site.length + 2) : title);
  const own = metricsOf(site, catalog).map((metric) => ({ ...metric, title: short(metric.title), ...(metric.chart_title && { chart_title: short(metric.chart_title) }) }));
  return chartsByGroup(own).flatMap(({ charts }) => charts).map((spec) => (
    { ...spec, title: capitalize(spec.title), labels: spec.metrics.length > 1 ? spec.metrics.map(({ title }) => capitalize(title)) : [''] }
  ));
}

/** What the button "Record memory and processor" adds. */
export const basicMetrics = (site: string, catalog: readonly Metric[]) => metricsOf(site, catalog).filter(({ id }) => id === `site.${site}.memory` || id === `site.${site}.cpu`).map(({ id }) => id);
