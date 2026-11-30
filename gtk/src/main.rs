mod app;
mod graph;
mod media;
mod wire;

use app::GolemApp;
use gpui_kit::{
    assets::AllAssets,
    component::{Root, TitleBar},
    *,
};

fn main() {
    gpui_kit::application()
        .with_assets(AllAssets)
        .run(|cx: &mut App| {
            gpui_kit::init(cx);
            cx.activate(true);

            let bounds = Bounds::centered(None, size(px(1180.0), px(780.0)), cx);
            let options = WindowOptions {
                window_bounds: Some(WindowBounds::Windowed(bounds)),
                titlebar: Some(TitleBar::title_bar_options()),
                window_min_size: Some(size(px(860.0), px(580.0))),
                ..Default::default()
            };

            cx.spawn(async move |cx| {
                cx.open_window(options, |window, cx| {
                    let view = cx.new(|cx| GolemApp::new(window, cx));
                    cx.new(|cx| Root::new(view, window, cx))
                })
                .expect("failed to open Golem Toolkit window");
            })
            .detach();
        });
}
