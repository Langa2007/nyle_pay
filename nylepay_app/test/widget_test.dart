import 'package:flutter_test/flutter_test.dart';
import 'package:nylepay_app/main.dart';

void main() {
  testWidgets('shows NylePay onboarding', (WidgetTester tester) async {
    await tester.pumpWidget(const NylePayApp());

    expect(find.text('NylePay'), findsOneWidget);
    expect(find.text('Create your NylePay access.'), findsOneWidget);
    expect(find.text('Continue'), findsOneWidget);
  });
}
