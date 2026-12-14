import 'dart:async';
import 'dart:io' show sleep;

import 'package:flutter/material.dart';

// A synthetic login for the native layer probe (docs/targets.md): two fields
// and a button, each with a semantics identifier, a screen after the login,
// and a button that stops the app's main thread for good. scripts/build-flutter-fixture.cjs puts this file into a generated
// project; nothing else of that project is kept in the repository.
void main() => runApp(const FixtureApp());

class FixtureApp extends StatelessWidget {
  const FixtureApp({super.key});
  @override
  Widget build(BuildContext context) => const MaterialApp(home: LoginPage());
}

class LoginPage extends StatefulWidget {
  const LoginPage({super.key});
  @override
  State<LoginPage> createState() => _LoginPageState();
}

class _LoginPageState extends State<LoginPage> {
  final username = TextEditingController();
  final password = TextEditingController();
  String status = 'Signed out';

  void submit() {
    final ok = username.text == 'ada@example.com' && password.text == 'correct-horse';
    if (!ok) {
      setState(() => status = 'Rejected');
      return;
    }
    Navigator.of(context).pushReplacement(MaterialPageRoute(builder: (_) => const HomePage()));
  }

  @override
  Widget build(BuildContext context) => Scaffold(
        body: SafeArea(
          child: Padding(
            padding: const EdgeInsets.all(24),
            child: Column(children: [
              Semantics(
                identifier: 'username',
                child: TextField(
                  controller: username,
                  decoration: const InputDecoration(hintText: 'Email address'),
                  // Reproduce a field that briefly echoes a write and then
                  // loses it on a later frame while the IME is attaching.
                  onChanged: (value) {
                    if (value == 'transient-input') {
                      Timer(const Duration(milliseconds: 200), () {
                        if (mounted && username.text == value) username.clear();
                      });
                    }
                  },
                ),
              ),
              const SizedBox(height: 16),
              Semantics(
                identifier: 'password',
                child: TextField(
                  controller: password,
                  obscureText: true,
                  decoration: const InputDecoration(hintText: 'Secret'),
                  onSubmitted: (_) => submit(),
                ),
              ),
              const SizedBox(height: 16),
              Semantics(
                identifier: 'login',
                child: ElevatedButton(onPressed: submit, child: const Text('Sign in')),
              ),
              const SizedBox(height: 16),
              Semantics(identifier: 'login.status', child: Text(status)),
              // An identifier equal to its label: the iOS driver refuses it.
              Semantics(identifier: 'twin.note', label: 'twin.note', child: const SizedBox(width: 40, height: 20)),
              // One second after the tap the thread that runs the app's
              // events sleeps and does not come back: an app that hangs.
              Semantics(
                identifier: 'freeze',
                child: TextButton(
                  onPressed: () => Timer(const Duration(seconds: 1), () => sleep(const Duration(hours: 1))),
                  child: const Text('Freeze'),
                ),
              ),
            ]),
          ),
        ),
      );
}

class HomePage extends StatefulWidget {
  const HomePage({super.key});
  @override
  State<HomePage> createState() => _HomePageState();
}

class _HomePageState extends State<HomePage> {
  bool opened = true;
  String detail = 'Ready for review';

  @override
  Widget build(BuildContext context) => Scaffold(
        body: SafeArea(
          child: Center(
            child: Column(mainAxisSize: MainAxisSize.min, children: [
              Semantics(identifier: 'home.title', child: Text(opened ? 'Welcome' : 'Closed')),
              if (opened) ...[
                Text(detail),
                ElevatedButton(
                  onPressed: () => setState(() => detail = 'Tab opened'),
                  child: const Text('Library\nTab 2 of 5'),
                ),
                Semantics(
                  link: true,
                  child: GestureDetector(
                    onTap: () => setState(() => detail = 'Link opened'),
                    child: const Text('Show details'),
                  ),
                ),
                // Only one button carries this label. A static text twin
                // must never become an action target.
                const Text('Close ✓ 👩‍💻'),
                ElevatedButton(onPressed: () => setState(() => opened = false), child: const Text('Close ✓ 👩‍💻')),
                for (var i = 0; i < 2; i++)
                  TextButton(onPressed: () => setState(() => opened = false), child: const Text('Duplicate')),
              ],
            ]),
          ),
        ),
      );
}
