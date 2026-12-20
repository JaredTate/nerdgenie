<!-- EX_PROMPT_8_FLIGHT_SIM_V2.md: a browser flight simulator ask written as a work
     order, the shape PROMPT_TEMPLATE_GUIDE.md explains. Evolves EX_PROMPT_7_FLIGHT_SIM.md
     with realistic Cessna 172 aircraft, cockpit, runway, terrain, and sky outcomes in Three.js
     so visual QA eliminates cartoonish primitives while keeping the prompt concise.
     Difficulty 9 of 10. Expected: five to twelve hours, thirteen tasks; the physics and the
     world are the hardest work in the set, and the time depends on the GPU and the model. -->

# Flight Simulator

## Goal

Build a complete, playable, browser-based 3D flight simulator demo from scratch in Three.js: the most realistic, graphically impressive, immersive flight simulator that can run inside a modern web browser while staying smooth. The aircraft is modeled after a **Cessna 172** — recognizable from every angle with believable proportions, smooth surfaces, and a real cockpit — flying over a natural, richly textured landscape rather than flat cartoon shapes. It is an actual flight experience, not an aircraft moving around a static scene: the player starts on the runway, takes off, flies a large world, stalls and recovers, approaches the airport, lands, or crashes and resets. The flight physics live in their own module, separate from the rendering, and every rule of them is proved by an automated test before it is built. The finished simulator looks and feels like a polished, photorealistic sim, and the person who flies it should think: I can't believe this is running entirely inside a web browser.

## Where

Create a new folder on the Desktop named exactly `Flight Simulator`, so the project lives at `~/Desktop/Flight Simulator`. Make it if it is not there. Put all source code, tests, assets and documentation inside it, and nothing anywhere else. Serve the simulator from that folder on port 8092.

## Done when

1. Every automated test passes and none is skipped. [tests pass: npm test]
2. The simulator loads in the browser and shows the Cessna 172 on the runway. [shows: "Flight Simulator" at http://127.0.0.1:8092]
3. A full flight has been flown in the Chrome window on the screen and each of these was seen and photographed: the take-off roll, the climb, a left turn and a right turn, a stall and the recovery, a crash into terrain and the reset, an airport approach, and a landing.
4. Every camera view works, cockpit, chase, external and orbit, with smooth transitions, seen and photographed, and visual inspection of the screenshots confirms a realistic Cessna 172, cockpit, runway, terrain, and sky with no cartoonish or boxy placeholder shapes.
5. The instruments show airspeed, altitude, heading, vertical speed, the artificial horizon, throttle, engine status, flaps, landing gear and the compass, readable at 1440 and at 1024 wide without covering the view.
6. The page exposes its state as `window.sim` (airspeed, altitude, heading, pitch, roll, throttle, gear, flaps, state, fps), and after a full flight it reports a frame rate that stayed smooth and the console shows no errors and no failed requests.
7. The whole test suite is green after the last change made during play testing, the performance pass and visual QA.

## Rules

These are the choices already made, so the work never has to make them.

- Tests first: write the test, watch it fail, write the code, watch it pass; the whole suite green before a task ends.
- Any framework, library or build step is fine. Three.js on WebGL is the natural choice. Whatever you choose, `npm test` runs the whole suite and `npm start` serves the simulator on port 8092.
- The Chrome window on the screen, driven with the browser tools, is how the simulator is opened, flown, photographed and checked. That window is how you see your work; inspect every screenshot critically and fix anything that looks flat, plastic, floating, or toy-like.
- Keep the flight physics in a pure module with a fixed time step, `step(state, controls, dt)`, that never touches the renderer, so every physics test is deterministic and the renderer only draws what the physics says.
- Keep every tunable value in one config file: mass, wing area, lift and drag coefficients, stall angle, thrust, gravity, control sensitivities, camera distances, fog and lighting values. Balancing is one edit.
- Expose the simulator's state on the page as `window.sim`, so the browser tool can ask the page questions while flying instead of reading pixels.
- Build the world for size and speed together: procedural terrain, instanced trees and buildings, level of detail, culling, object pooling, and shaders where they pay for themselves. Measure the frame rate before and after each graphics step.
- When a test will not pass, write the failure and its cause into the record and take another route. When the page will not open or renders black, read the console, fix it, and open it again. The job is finished when every done line is met.

## Tasks

1. Scaffold: `package.json`, a test runner, `index.html`, the renderer dependency, one smoke test, `npm test` and `npm start` working on 8092. Done when the smoke test passes and the page is served. (Details: Engineering)
2. The physics core: aircraft state, throttle and thrust, lift, drag, gravity, velocity and inertia, altitude, heading, pitch, roll and yaw integrated with a fixed step. Done when the physics tests pass. (Details: Aircraft, Tests required)
3. Stall, ground contact, landing, crash and reset: stall conditions and recovery, ground collision, a landing that counts and a crash that counts, reset to the runway. Done when their tests pass. (Details: Aircraft, Gameplay, Tests required)
4. Controls: keyboard and mouse mapped to smoothed control inputs, throttle, pitch, roll, rudder, flaps, gear, brakes, camera keys, reset. Done when the controls and UI state tests pass. (Details: Controls, Tests required)
5. The world: realistic textured terrain with rocky mountain ridges, wooded valleys, patchwork fields, shoreline and reflective water, roads, a detailed general-aviation airport with weathered asphalt runway, crisp threshold/centerline/touchdown markings, taxiways, hangars, tower, windsock, and grounded instanced trees with level of detail and culling. Done when the scene renders in Chrome with the runway and terrain visible and the frame rate is measured. (Details: World, Performance)
6. Sky and atmosphere: sunlit physical sky gradient with warm horizon scatter, glowing sun, directional sunlight with crisp ground and self-shadows, natural aerial haze that blends distant mountains into the horizon, and soft layered volumetric-feeling clouds. Done when each is seen in Chrome and the frame rate is still smooth. (Details: Graphics)
7. The aircraft on screen: a realistic, sculpted **Cessna 172** exterior and cockpit interior — smoothly contoured fuselage and cowling, strut-braced high wings with airfoil profile, swept tail fin, spinning nose propeller with motion-blur disc, realistic painted metal livery with subtle reflection, tinted cockpit glass, landing/navigation/strobe lights, runway edge and approach lights, animated control surfaces, flaps, and gear, and water reflections where practical. Done when the Cessna 172 is seen and verified from outside and from the cockpit. (Details: Graphics, Cameras)
8. Cameras: cockpit, chase, external and orbit, with smooth transitions and a camera state module. Done when the camera tests pass and each view is seen. (Details: Cameras, Tests required)
9. Instruments and HUD: airspeed, altitude, heading, vertical speed, artificial horizon, throttle, engine status, flaps, gear, compass, readable and unobtrusive. Done when the UI state tests pass and done line 5 is met. (Details: Instruments and HUD)
10. Fly it in Chrome: take off, climb, turn both ways, aggressive manoeuvres, stall and recover, fly into terrain, approach, several landings, every camera, every control, resize the window, watch the console. Fix what the flight shows. Done when done line 3 is met. (Details: Browser play testing)
11. The performance pass: profile, then instancing, level of detail, pooling and culling where the profile says; fix physics instability and animation-frame problems. Done when done line 6 is met. (Details: Performance)
12. Visual QA: photograph the Cessna 172 exterior, the cockpit, the terrain, the horizon, the sky, the runway, the water and the HUD at 1440 and 1024 wide, once each, and inspect every screenshot critically against done lines 4 and 5; fix anything that looks boxy, flat, floating, or cartoonish, then run the whole suite once more and finish. Done when done lines 4 and 5 are met. (Details: Visual QA)
13. Final regression: the whole suite after every fix, one more flight with a take-off, a stall, a landing and every camera, the console checked. Done when done line 7 is met.

## Details

### Aircraft

A **Cessna 172** (high-wing single-engine piston aircraft, using a retractable 172RG tricycle landing gear — nosewheel and two main wheels, never a taildragger — so landing gear operation remains fully playable) with believable flight behaviour: pitch, roll, yaw, throttle, lift, drag, gravity, airspeed, altitude, stall behaviour, ground collision, basic landing behaviour, and inertia and momentum. The physics need not match a certified simulator, but they must feel believable, consistent, and substantially more realistic than arcade movement: lift grows with airspeed and angle of attack up to the stall angle and collapses past it, drag grows with speed and with flaps and gear, thrust follows the throttle with lag, and the aircraft keeps its momentum through turns.

Visually, the aircraft must read unmistakably as a real Cessna 172 rather than stacked cylinders or boxes: a smoothly tapered lofted fuselage and engine cowling with air intakes, a high-mounted wing with gentle upward dihedral, wing struts, and tapered tips, a swept vertical stabilizer with dorsal fin, a spinning propeller that transitions to a semi-transparent blur disc at speed, crisp painted-aluminum livery with sky environment reflections and panel seams, transparent tinted cabin windows, working navigation lights (red left wingtip, green right wingtip), strobe, and landing light, and visibly deflecting ailerons, elevator, rudder, flaps, and tricycle landing gear.

### Controls

Keyboard controls, and mouse controls where practical: throttle up and down, pitch up and down, roll left and right, rudder, flaps, landing gear, brakes, camera controls, reset. Inputs are smoothed so control feels responsive without being jerky or over-sensitive.

### World

A large, natural, visually convincing landscape — never flat untextured green hills or floating cone trees. Include varied terrain with weathered rock slopes, snow-dusted high ridges, rich grassy valleys, patchwork farmland, shorelines, reflective water with subtle ripples, roads, and a believable general-aviation airport. The runway should look like real weathered dark asphalt with rubber tire marks at the touchdown zone, crisp white centerline dashes, piano-key threshold stripes, runway numbers, edge markings, taxiways, hangars, a small control tower, and runway lights. Trees and buildings must sit firmly grounded on the terrain with natural variation in shape and color. The world must feel vast; the aircraft must never feel like it is flying over a tiny game board.

### Graphics

Photorealistic visual quality in Three.js is a major priority — avoid flat plastic shading, raw unstyled boxes/cylinders, or flat oval clouds. Aim for rich surface detail and realistic natural lighting: believable material roughness and subtle metallic sheen on the aircraft, fine surface grain on terrain and asphalt, crisp shadows cast by the aircraft and airport structures, a sunlit atmospheric sky with warm horizon haze that softens distant ridges, soft multi-layered sunlit cumulus clouds with light tops and shaded undersides, reflective sunlit water, natural filmic color balance, landing lights, runway lights, and smooth animations. Balance visual quality against browser performance; a smooth frame rate wins over one more effect.

### Cameras

Cockpit view seated in the left seat behind a realistic Cessna 172 instrument panel with live gauges mounted cleanly in front of the panel face, matte glare shield below eye level, steering yoke, unobstructed windshield, side window pillars, and high-wing overhang looking out over the cowling and spinning propeller; plus a chase camera, external aircraft view, and a free or orbit camera. Transitions are smooth.

### Instruments and HUD

Airspeed, altitude, heading, vertical speed, artificial horizon, throttle, engine status, flaps, gear, compass. Polished, crisp, and readable without covering too much of the screen.

### Gameplay

The player can start on or near the runway, increase throttle, accelerate, take off, fly around the world, climb, descend, turn, stall when flown badly, recover from a reasonable stall, approach the airport, land, and crash when terrain is hit too hard. After a crash, reset.

### Engineering

Clean, modular, maintainable code. The physics separated from the rendering so they can be tested deterministically. The test suite run after every change; a failing test fixed before anything else is built. Documentation in the folder: how to run, how to test, the controls, and how the parts fit.

### Tests required

Aircraft state; throttle; acceleration; lift; drag; gravity; velocity; altitude; heading; pitch; roll; yaw; stall conditions and recovery; collision detection; landing state; crash state; reset; camera state; controls and input smoothing; UI and instrument state.

### Performance

Profile and optimise. Check for low frame rates, unnecessary draw calls, excessive polygons, expensive shaders, memory leaks, excessive object creation, inefficient terrain, poorly optimised vegetation, physics instability, animation-frame problems. Use instancing, level of detail, object pooling, culling and efficient rendering where they help. Aim for a smooth, responsive experience in Chrome, and read the frame rate from `window.sim.fps` before and after each change.

### Browser play testing

Only after the whole suite passes, open the simulator in the Chrome window and fly it like a person. Take off from the runway, climb, turn left and right, test pitch, roll and yaw, test the throttle response, attempt aggressive manoeuvres, stall the aircraft on purpose and recover, fly toward terrain and check the crash, fly an airport approach, attempt several landings, test every camera view and every control, resize the browser, inspect the console, and watch smoothness. Checking that buttons respond is not a test; actually fly it.

### Visual QA

One pass as a pilot would see it, photographing each of these once at 1440 and 1024 wide and visually inspecting every screenshot against done lines 4 and 5:

- the Cessna 172 exterior and the cockpit interior
- terrain, grounded vegetation, horizon, sky, clouds, lighting and shadows
- the runway markings, the airport buildings and the water
- the HUD and the instruments, readable
- each camera view and its transition
- the console, with no errors

Fix anything that breaks a done line or still looks cartoonish, flat, boxy, or floating; then run the whole suite once more and finish.
