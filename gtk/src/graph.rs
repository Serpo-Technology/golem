#![allow(dead_code)]

use crate::wire::{FragmentInfo, LinkInfo};
use gpui_kit::{component::ActiveTheme, *};
use std::collections::{HashMap, HashSet};

#[derive(Clone, Debug)]
pub struct GraphNode {
    pub id: u64,
    pub label: String,
    pub full_label: String,
    pub kind: String,
    pub category: String,
    pub channel: String,
    pub weight: f64,
    pub degree: usize,
    pub x: f32, // normalized [-1, 1]
    pub y: f32, // normalized [-1, 1]
}

#[derive(Clone, Debug)]
pub struct NeighborEdge {
    pub rel: String,
    pub target: String,
    pub outgoing: bool,
    pub weight: f64,
}

#[derive(Clone, Debug)]
pub struct GraphEdge {
    pub from_idx: usize,
    pub to_idx: usize,
    pub rel: String,
}

#[derive(Default)]
pub struct MemoryGraph {
    pub nodes: Vec<GraphNode>,
    pub edges: Vec<GraphEdge>,
    pub neighbors_by_id: HashMap<u64, Vec<NeighborEdge>>,
    pub selected: Option<usize>,
    pub zoom: f32,
    pub pan_x: f32,
    pub pan_y: f32,
    pub total_fragments: usize,
    pub total_links: usize,
    pub concept_only: bool,
}

impl MemoryGraph {
    pub fn new() -> Self {
        Self {
            zoom: 1.0,
            concept_only: true,
            ..Default::default()
        }
    }

    pub fn load(&mut self, fragments: &[FragmentInfo], links: &[LinkInfo], filter: &str) {
        self.total_fragments = fragments.len();
        self.total_links = links.len();
        self.selected = None;

        let q = filter.trim().to_lowercase();
        let mut degree_map: HashMap<u64, usize> = HashMap::new();
        for l in links {
            *degree_map.entry(l.from).or_default() += 1;
            *degree_map.entry(l.to).or_default() += 1;
        }

        // Select up to 140 highest-signal nodes (concepts first, or matching query).
        let mut candidates: Vec<&FragmentInfo> = fragments
            .iter()
            .filter(|f| {
                if !q.is_empty() {
                    return f.content.to_lowercase().contains(&q)
                        || f.category.to_lowercase().contains(&q)
                        || f.kind.to_lowercase().contains(&q);
                }
                if self.concept_only {
                    f.kind == "concept"
                } else {
                    true
                }
            })
            .collect();

        candidates.sort_by(|a, b| {
            let da = degree_map.get(&a.id).copied().unwrap_or(0);
            let db = degree_map.get(&b.id).copied().unwrap_or(0);
            db.cmp(&da)
                .then_with(|| b.weight.partial_cmp(&a.weight).unwrap_or(std::cmp::Ordering::Equal))
        });
        candidates.truncate(120);

        let id_to_idx: HashMap<u64, usize> = candidates
            .iter()
            .enumerate()
            .map(|(i, f)| (f.id, i))
            .collect();

        // Arrange in concentric golden-angle rings by degree so hubs sit near center.
        let n = candidates.len().max(1) as f32;
        let golden = 2.399_963_2_f32;
        self.nodes = candidates
            .iter()
            .enumerate()
            .map(|(i, f)| {
                let r = ((i as f32 + 0.5) / n).sqrt() * 0.88;
                let theta = i as f32 * golden;
                let full_label = f.content.clone();
                let mut label = full_label.clone();
                if label.len() > 26 {
                    label.truncate(25);
                    label.push('…');
                }
                GraphNode {
                    id: f.id,
                    label,
                    full_label,
                    kind: if f.kind.is_empty() {
                        "episodic".to_string()
                    } else {
                        f.kind.clone()
                    },
                    category: f.category.clone(),
                    channel: f.channel.clone(),
                    weight: f.weight,
                    degree: degree_map.get(&f.id).copied().unwrap_or(0),
                    x: r * theta.cos(),
                    y: r * theta.sin(),
                }
            })
            .collect();

        let all_labels: HashMap<u64, String> = fragments
            .iter()
            .map(|f| (f.id, f.content.clone()))
            .collect();
        self.neighbors_by_id.clear();
        for l in links {
            if l.from == l.to {
                continue;
            }
            if id_to_idx.contains_key(&l.from)
                && let Some(target) = all_labels.get(&l.to)
            {
                self.neighbors_by_id.entry(l.from).or_default().push(NeighborEdge {
                    rel: l.rel.clone(),
                    target: target.clone(),
                    outgoing: true,
                    weight: l.weight,
                });
            }
            if id_to_idx.contains_key(&l.to)
                && let Some(src) = all_labels.get(&l.from)
            {
                self.neighbors_by_id.entry(l.to).or_default().push(NeighborEdge {
                    rel: l.rel.clone(),
                    target: src.clone(),
                    outgoing: false,
                    weight: l.weight,
                });
            }
        }
        for list in self.neighbors_by_id.values_mut() {
            list.sort_by(|a, b| {
                b.weight
                    .partial_cmp(&a.weight)
                    .unwrap_or(std::cmp::Ordering::Equal)
            });
            list.truncate(24);
        }

        let mut seen = HashSet::new();
        self.edges.clear();
        for l in links {
            if let (Some(&fi), Some(&ti)) = (id_to_idx.get(&l.from), id_to_idx.get(&l.to))
                && fi != ti
                && seen.insert((fi.min(ti), fi.max(ti)))
            {
                self.edges.push(GraphEdge {
                    from_idx: fi,
                    to_idx: ti,
                    rel: l.rel.clone(),
                });
                if self.edges.len() >= 400 {
                    break;
                }
            }
        }
    }

    pub fn node_color(node: &GraphNode, is_dark: bool) -> Hsla {
        match (node.kind.as_str(), node.category.as_str()) {
            ("concept", "relation") => {
                if is_dark {
                    hsla(0.11, 0.78, 0.62, 1.0)
                } else {
                    hsla(0.09, 0.80, 0.44, 1.0)
                }
            }
            ("concept", "category") | ("concept", "class") => {
                if is_dark {
                    hsla(0.76, 0.72, 0.68, 1.0)
                } else {
                    hsla(0.76, 0.65, 0.48, 1.0)
                }
            }
            ("concept", _) => {
                if is_dark {
                    hsla(0.57, 0.78, 0.62, 1.0)
                } else {
                    hsla(0.58, 0.78, 0.44, 1.0)
                }
            }
            ("word", _) => {
                if is_dark {
                    hsla(0.41, 0.62, 0.58, 1.0)
                } else {
                    hsla(0.42, 0.68, 0.38, 1.0)
                }
            }
            _ => {
                if is_dark {
                    hsla(0.0, 0.0, 0.60, 1.0)
                } else {
                    hsla(0.0, 0.0, 0.46, 1.0)
                }
            }
        }
    }
}

pub fn render_graph_canvas(
    nodes: Vec<GraphNode>,
    edges: Vec<GraphEdge>,
    selected: Option<usize>,
    zoom: f32,
    pan_x: f32,
    pan_y: f32,
    cx: &App,
) -> impl IntoElement {
    let is_dark = cx.theme().mode.is_dark();
    let edge_color = if is_dark {
        hsla(0.0, 0.0, 1.0, 0.12)
    } else {
        hsla(0.0, 0.0, 0.0, 0.11)
    };
    let highlight_edge = cx.theme().primary.opacity(0.65);
    let ring_color = cx.theme().foreground;
    let label_color = cx.theme().foreground;

    let mut neighbors = HashSet::new();
    if let Some(sel) = selected {
        neighbors.insert(sel);
        for e in &edges {
            if e.from_idx == sel {
                neighbors.insert(e.to_idx);
            } else if e.to_idx == sel {
                neighbors.insert(e.from_idx);
            }
        }
    }

    canvas(
        move |_bounds, _window, _cx| (),
        move |bounds, _, window, _cx| {
            let cx_pt = bounds.origin.x + bounds.size.width * 0.5 + px(pan_x);
            let cy_pt = bounds.origin.y + bounds.size.height * 0.5 + px(pan_y);
            let scale = bounds.size.width.min(bounds.size.height) * 0.46 * zoom;

            let pos = |n: &GraphNode| -> Point<Pixels> {
                point(cx_pt + scale * n.x, cy_pt + scale * n.y)
            };

            // Paint edges first.
            for e in &edges {
                let Some(a) = nodes.get(e.from_idx) else {
                    continue;
                };
                let Some(b) = nodes.get(e.to_idx) else {
                    continue;
                };
                let is_hi = selected
                    .map(|s| e.from_idx == s || e.to_idx == s)
                    .unwrap_or(false);
                let mut builder = PathBuilder::stroke(px(if is_hi { 1.8 } else { 1.0 }));
                builder.move_to(pos(a));
                builder.line_to(pos(b));
                if let Ok(path) = builder.build() {
                    window.paint_path(path, if is_hi { highlight_edge } else { edge_color });
                }
            }

            // Paint nodes.
            for (idx, n) in nodes.iter().enumerate() {
                let p = pos(n);
                let radius = (4.5 + (n.degree as f32).sqrt().min(7.0)) * zoom.clamp(0.7, 1.5);
                let dimmed = selected.is_some() && !neighbors.contains(&idx);
                let mut fill_col = MemoryGraph::node_color(n, is_dark);
                if dimmed {
                    fill_col = fill_col.opacity(0.25);
                }
                let node_bounds = Bounds::centered_at(p, size(px(radius * 2.0), px(radius * 2.0)));
                window.paint_quad(quad(
                    node_bounds,
                    Corners::all(px(radius)),
                    fill_col,
                    Edges::all(px(if selected == Some(idx) { 2.0 } else { 0.0 })),
                    ring_color,
                    BorderStyle::Solid,
                ));

                // Draw crisp labels on hub nodes or selected neighborhood.
                if idx < 22 || neighbors.contains(&idx) {
                    let run = TextRun {
                        len: n.label.len(),
                        font: window.text_style().font(),
                        color: if dimmed {
                            label_color.opacity(0.25)
                        } else {
                            label_color.opacity(0.88)
                        },
                        background_color: None,
                        underline: None,
                        strikethrough: None,
                    };
                    let shaped = window.text_system().shape_line(
                        n.label.clone().into(),
                        px(11.0),
                        &[run],
                        None,
                    );
                    let _ = shaped.paint(
                        point(p.x + px(radius + 4.0), p.y - px(6.0)),
                        px(14.0),
                        TextAlign::Left,
                        None,
                        window,
                        _cx,
                    );
                }
            }
        },
    )
    .size_full()
}
