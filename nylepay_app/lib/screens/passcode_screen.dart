part of '../main.dart';

class PasscodeScreen extends StatefulWidget {
  const PasscodeScreen({
    super.key,
    required this.pinVerifier,
    required this.biometricsEnabled,
    required this.onUnlock,
  });

  final LocalPinVerifier pinVerifier;
  final bool biometricsEnabled;
  final VoidCallback onUnlock;

  @override
  State<PasscodeScreen> createState() => _PasscodeScreenState();
}

class _PasscodeScreenState extends State<PasscodeScreen> {
  String _input = '';

  void _tap(String value) {
    if (_input.length == 4) return;
    setState(() => _input += value);
    if (_input.length == 4) {
      Future<void>.delayed(const Duration(milliseconds: 120), () {
        if (!mounted) return;
        if (widget.pinVerifier.matches(_input)) {
          widget.onUnlock();
        } else {
          ScaffoldMessenger.of(context).showSnackBar(
            const SnackBar(
              content: Text('Wrong PIN. Try again.'),
              behavior: SnackBarBehavior.floating,
            ),
          );
          setState(() => _input = '');
        }
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      body: SafeArea(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Column(
            children: [
              const Spacer(),
              const BrandLockup(centered: true),
              const SizedBox(height: 34),
              const Text(
                'Enter your PIN',
                style: TextStyle(fontSize: 28, fontWeight: FontWeight.w800),
              ),
              const SizedBox(height: 8),
              const Text(
                'Use your 4 digit NylePay PIN to continue.',
                style: TextStyle(color: NyleColors.slate),
              ),
              const SizedBox(height: 28),
              PinDots(length: _input.length),
              const SizedBox(height: 28),
              NumberPad(
                onTap: _tap,
                onDelete: () {
                  if (_input.isNotEmpty) {
                    setState(
                      () => _input = _input.substring(0, _input.length - 1),
                    );
                  }
                },
                onBiometric: widget.biometricsEnabled ? widget.onUnlock : null,
              ),
              const Spacer(),
            ],
          ),
        ),
      ),
    );
  }
}
